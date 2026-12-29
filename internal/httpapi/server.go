// Package httpapi serves the myrest HTTP API: it maps a request to a resource
// of the schema cache and answers with JSON rows or with the error envelope.
package httpapi

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"

	"github.com/jonbaldie/myrest/internal/config"
	"github.com/jonbaldie/myrest/internal/jwt"
	"github.com/jonbaldie/myrest/internal/prefer"
	"github.com/jonbaldie/myrest/internal/rpcexec"
	"github.com/jonbaldie/myrest/internal/schemacache"
)

// Options holds what a myrest listener needs: where to bind, the resolved
// settings, the schema cache, the reader that runs the read as the database
// role of the request, the writer that runs table writes, the routine executor
// that runs POST /rpc and GET /rpc (or the caller adapter), and the logger.
// Log takes what the operator must see and the client must not; it defaults
// to the logger of the log package.
type Options struct {
	Addr     string
	Settings config.Settings
	Cache    *schemacache.Cache
	Reader   Reader
	Writer   Writer
	Executor rpcexec.Executor
	Caller   Caller
	Log      *log.Logger
	// TLSCertFile and TLSKeyFile enable native TLS when both are set.
	TLSCertFile string
	TLSKeyFile  string
	// TLSCertificate enables native TLS for an embedded caller that already
	// loaded a certificate.
	TLSCertificate *tls.Certificate
	// AllowInsecureHTTP opts a non-loopback JWT listener out of the safe
	// transport policy, for a TLS-terminating proxy or a trusted private
	// network.
	AllowInsecureHTTP bool
}

// Service is a running myrest HTTP listener.
type Service struct {
	server   *http.Server
	listener net.Listener
	settings config.Settings
	cache    *schemacache.Cache
	reader   Reader
	writer   Writer
	executor rpcexec.Executor
	verifier *jwt.Verifier
	log      *log.Logger
	secure   bool
}

// Listen binds the address of the options and returns a Service ready to Serve.
func Listen(options Options) (*Service, error) {
	logger := options.Log
	if logger == nil {
		logger = log.Default()
	}

	verifier, err := buildVerifier(options.Settings.JWT)
	if err != nil {
		return nil, err
	}
	listener, tlsConfig, err := bindListener(options)
	if err != nil {
		return nil, err
	}
	secure := tlsConfig != nil

	executor := options.Executor
	if executor == nil && options.Caller != nil {
		executor = rpcexec.New(options.Caller, options.Settings.DB.TxEnd)
	}

	service := &Service{
		listener: listener,
		settings: options.Settings,
		cache:    options.Cache,
		reader:   options.Reader,
		writer:   options.Writer,
		executor: executor,
		verifier: verifier,
		log:      logger,
		secure:   secure,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", withPrefer(service.writeRoot))
	mux.HandleFunc("GET /{table}", withPrefer(service.readTable))
	mux.HandleFunc("HEAD /{table}", withPrefer(service.readTable))
	mux.HandleFunc("POST /{table}", withPrefer(service.insertTable))
	mux.HandleFunc("PATCH /{table}", withPrefer(service.patchTable))
	mux.HandleFunc("PUT /{table}", withPrefer(service.putTable))
	mux.HandleFunc("DELETE /{table}", withPrefer(service.deleteTable))
	mux.HandleFunc("OPTIONS /{table}", withPrefer(service.optionsTable))
	mux.HandleFunc("POST /rpc/{name}", withPrefer(service.callRoutine))
	mux.HandleFunc("GET /rpc/{name}", withPrefer(service.getRoutine))
	mux.HandleFunc("OPTIONS /rpc/{name}", withPrefer(service.optionsRoutine))
	mux.HandleFunc("/", writeNoHandler)
	service.server = &http.Server{
		Handler:   withCORS(options.Settings.Server.CORSAllowedOrigins, mux),
		TLSConfig: tlsConfig,
	}
	return service, nil
}

func buildVerifier(settings config.JWTSettings) (*jwt.Verifier, error) {
	if settings.Secret == "" {
		return nil, nil
	}
	verifier, err := jwt.New(settings.Options())
	if err != nil {
		return nil, fmt.Errorf("jwt settings: %w", err)
	}
	return verifier, nil
}

func bindListener(options Options) (net.Listener, *tls.Config, error) {
	tlsConfig, err := listenerTLSConfig(options)
	if err != nil {
		return nil, nil, err
	}
	loopback, err := loopbackAddress(options.Addr)
	if err != nil {
		return nil, nil, err
	}
	if options.Settings.JWT.Secret != "" && !loopback &&
		tlsConfig == nil && !options.AllowInsecureHTTP {
		return nil, nil, errors.New("JWT authentication on a non-loopback address requires TLS or MYREST_ALLOW_INSECURE_HTTP=true")
	}
	listener, err := net.Listen("tcp", options.Addr)
	if err != nil {
		return nil, nil, err
	}
	if tlsConfig != nil {
		listener = tls.NewListener(listener, tlsConfig)
	}
	return listener, tlsConfig, nil
}

func listenerTLSConfig(options Options) (*tls.Config, error) {
	if (options.TLSCertFile == "") != (options.TLSKeyFile == "") {
		return nil, errors.New("TLS certificate and key files must be set together")
	}
	if options.TLSCertificate != nil && options.TLSCertFile != "" {
		return nil, errors.New("a TLS certificate may be loaded by file or by value, not both")
	}

	var certificate *tls.Certificate
	if options.TLSCertFile != "" {
		loaded, err := tls.LoadX509KeyPair(options.TLSCertFile, options.TLSKeyFile)
		if err != nil {
			return nil, errors.New("TLS certificate or key file is invalid")
		}
		certificate = &loaded
	} else {
		certificate = options.TLSCertificate
	}
	if certificate == nil {
		return nil, nil
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{*certificate},
	}, nil
}

func loopbackAddress(address string) (bool, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false, errors.New("listen address must contain a host and port")
	}
	if strings.EqualFold(host, "localhost") {
		return true, nil
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback(), nil
}

// preferHandler answers one route with the parsed Prefer header.
type preferHandler func(http.ResponseWriter, *http.Request, prefer.Preferences)

// withPrefer parses the Prefer header once per request, so every check of the
// route reads the same preferences.
func withPrefer(handler preferHandler) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		handler(writer, request, prefer.Parse(request.Header.Values("Prefer")))
	}
}

// Serve accepts connections until Close is called.
func (s *Service) Serve() error {
	return s.server.Serve(s.listener)
}

// URL returns the base URL of the running service.
func (s *Service) URL() string {
	scheme := "http"
	if s.secure {
		scheme = "https"
	}
	return scheme + "://" + s.listener.Addr().String()
}

// Close stops the service listener.
func (s *Service) Close() error {
	return s.server.Close()
}
