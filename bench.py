import pathlib, statistics, subprocess, sys, time
root = pathlib.Path(__file__).resolve().parent
expected = (root/'packages').read_text().splitlines()
assert len(expected) == 17
count, label, *tags = sys.argv[1:]
command = 'echo START; make build; test -x bin/myrest; echo BUILT; make test; echo DONE'
print('tag run startup_s build_s test_s total_s packages errors', flush=True)
times = {tag:[] for tag in tags}
for i in range(int(count)):
    for tag in tags:
        start = time.monotonic()
        proc = subprocess.Popen(['docker','run','--rm','--network','none','myrest-hill:'+tag,'sh','-ec',command],stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        markers = [start]
        lines = []
        with (root/f'{label}-{tag}-{i}.log').open('w') as log:
            for line in proc.stdout:
                if line.strip() in ('START','BUILT','DONE'):
                    markers.append(time.monotonic())
                lines.append(line)
                log.write(line)
        rc = proc.wait()
        total = time.monotonic()-start
        packages = sorted(line.split()[1] for line in lines if line.startswith('ok '))
        errors = int(bool(rc)) + int(packages != expected) + int(len(markers)!=4) + sum('(cached)' in line or line.startswith('FAIL') for line in lines)
        print(tag, i+1, *[round(b-a,3) for a,b in zip(markers,markers[1:])], round(total,3), len(packages), errors,flush=True)
        if errors:
            sys.exit(1)
        times[tag].append(total)
for tag,vals in times.items():
    print(tag,'median/min/max',*(round(f(vals),3) for f in (statistics.median,min,max)))
