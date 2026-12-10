#!/usr/bin/env python3
"""Measure complete FIG SDK Open (not metadata-only inspect) on fixed builds."""
import argparse
import hashlib
import json
import os
import platform
import re
import statistics
import subprocess
import tempfile
from pathlib import Path

def digest(p):
    with open(p,"rb") as f:
        return hashlib.file_digest(f,"sha256").hexdigest()

def percentile(values,p):
    return sorted(values)[max(0,(len(values)*p+99)//100-1)]

def main():
    a=argparse.ArgumentParser()
    for name in ("baseline","candidate","baseline-commit","candidate-commit","fixture-root","output"):
        a.add_argument("--"+name,required=True)
    a.add_argument("--samples",type=int,default=20)
    a.add_argument("--fixtures",nargs="+",default=["slots","gold-preview","material3","nuxtui"])
    a.add_argument("--gomaxprocs",type=int,default=4)
    args=a.parse_args()
    if not 1<=args.samples<=100 or not 1<=args.gomaxprocs<=80:a.error("invalid sample count or CPU count")
    env=dict(os.environ,GOMAXPROCS=str(args.gomaxprocs))
    binaries={k:str(Path(getattr(args,k)).resolve()) for k in ("baseline","candidate")}
    results={"schemaVersion":1,"method":"Complete SDK Open, identical fixture inputs; alternating independently launched test binaries, 1x benchmark per launch, two warmups. RSS is process peak including fixture read and Go runtime.",
             "environment":{"platform":platform.platform(),"cpuAffinity":sorted(os.sched_getaffinity(0)) if hasattr(os,"sched_getaffinity") else None,"GOMAXPROCS":args.gomaxprocs},
             "versions":{k:{"commit":getattr(args,k+"_commit"),"sha256":digest(b)} for k,b in binaries.items()},"fixtures":{}}
    root=Path(args.fixture_root).resolve()
    # BenchmarkDesignOpen loads fixtures under testdata/fixtures.
    cwd=root.parent.parent
    with tempfile.TemporaryDirectory() as td:
        rss=Path(td)/"rss.txt"
        for name in args.fixtures:
            f=root/(name+".fig")
            rows={k:[] for k in binaries}
            for i in range(args.samples+2):
                for k in (list(binaries) if i%2==0 else list(reversed(binaries))):
                    cmd=["/usr/bin/time","-f","%M","-o",str(rss),binaries[k],"-test.run","^$","-test.bench","^BenchmarkDesignOpen/"+name+"$","-test.benchtime","1x","-test.benchmem"]
                    out=subprocess.check_output(cmd,text=True,cwd=cwd,env=env,timeout=120)
                    line=next(x for x in out.splitlines() if x.startswith("BenchmarkDesignOpen/"))
                    m=re.search(r"(\d+) ns/op\s+(?:[\d.]+ MB/s\s+)?(\d+) B/op\s+(\d+) allocs/op",line)
                    if not m:raise RuntimeError(line)
                    if i>=2:rows[k].append({"ns":int(m[1]),"allocatedBytes":int(m[2]),"allocations":int(m[3]),"peakRssKiB":int(rss.read_text().strip())})
            stats={}
            for k,s in rows.items():
                stats[k]={"samples":s,"p50Ms":statistics.median(x["ns"] for x in s)/1e6,"p95Ms":percentile([x["ns"] for x in s],95)/1e6,
                          "allocatedBytesMedian":statistics.median(x["allocatedBytes"] for x in s),"allocationsMedian":statistics.median(x["allocations"] for x in s),
                          "peakRssKiBMedian":statistics.median(x["peakRssKiB"] for x in s)}
            results["fixtures"][name]={"bytes":f.stat().st_size,"sha256":digest(f),"versions":stats}
            print(name,{k:{m:round(v,2) for m,v in s.items() if m!="samples"} for k,s in stats.items()},flush=True)
            # Checkpoint completed fixtures; interrupted work is explicit.
            Path(args.output).write_text(json.dumps(results,indent=2)+"\n")
if __name__=="__main__":main()
