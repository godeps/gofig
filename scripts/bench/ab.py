#!/usr/bin/env python3
"""Interleaved A/B CLI measurements with machine-readable raw samples."""
import argparse
import hashlib
import json
import os
import platform
import statistics
import subprocess
import tempfile
import time
from pathlib import Path

def sha(p):
    with open(p,"rb") as f:
        return hashlib.file_digest(f,"sha256").hexdigest()

def q(data,p):
    return sorted(data)[max(0,(len(data)*p+99)//100-1)]

def main():
    a=argparse.ArgumentParser()
    for field in ("baseline","candidate","baseline-commit","candidate-commit","fixture","id","output"):
        a.add_argument("--"+field,required=True)
    a.add_argument("--samples",type=int,default=100)
    a.add_argument("--gomaxprocs",type=int,default=4)
    a.add_argument("--rss-samples",type=int,default=0)
    args=a.parse_args()
    if not 1<=args.samples<=10000 or args.gomaxprocs<1 or not 0<=args.rss_samples<=100:
        a.error("invalid sample count or GOMAXPROCS")
    env=dict(os.environ,GOMAXPROCS=str(args.gomaxprocs))
    binaries={"baseline":str(Path(args.baseline).resolve()),"candidate":str(Path(args.candidate).resolve())}
    data={"schemaVersion":1,"method":"alternating A/B fresh processes, 3 warmups; warm filesystem cache; no compilation",
          "env":{"platform":platform.platform(),"cpuCount":os.cpu_count(),"cpuAffinity":sorted(os.sched_getaffinity(0)) if hasattr(os,"sched_getaffinity") else None,"GOMAXPROCS":args.gomaxprocs,"goVersion":subprocess.check_output(["go","version"],text=True).strip()},
          "fixture":{"name":Path(args.fixture).name,"bytes":os.path.getsize(args.fixture),"sha256":sha(args.fixture)},
          "binaries":{k:{"commit":getattr(args,k+"_commit"),"sha256":sha(v)} for k,v in binaries.items()},"scenarios":{}}
    with tempfile.TemporaryDirectory() as td:
        out=Path(td)/"output.fig"
        fixture=str(Path(args.fixture).resolve())
        tests={"help":["--help"],"inspect":["inspect","--input",fixture],
               "renameSave":["rename","--input",fixture,"--id",args.id,"--name","Benchmark changed","--output",str(out)]}
        for name,cmd in tests.items():
            raw={k:[] for k in binaries};sizes={k:[] for k in binaries}
            for i in range(args.samples+3):
                order=list(binaries) if i%2==0 else list(reversed(binaries))
                for version in order:
                    out.unlink(missing_ok=True)
                    t=time.perf_counter_ns()
                    r=subprocess.run([binaries[version],*cmd],stdout=subprocess.DEVNULL,stderr=subprocess.PIPE,env=env,timeout=120)
                    dt=(time.perf_counter_ns()-t)/1e6
                    if r.returncode:
                        raise RuntimeError(f"{name} {version}: {r.stderr.decode(errors='replace')[:300]}")
                    if i>=3:
                        raw[version].append(dt)
                        if out.exists(): sizes[version].append(out.stat().st_size)
            data["scenarios"][name]={k:{"samplesMs":v,"p50Ms":statistics.median(v),"p95Ms":q(v,95),"p99Ms":q(v,99),"outputSizes":sizes[k]} for k,v in raw.items()}
            if args.rss_samples:
                rss_file=Path(td)/"rss.txt"
                for version,binary in binaries.items():
                    rss=[]
                    for i in range(args.rss_samples):
                        out.unlink(missing_ok=True)
                        r=subprocess.run(["/usr/bin/time","-f","%M","-o",str(rss_file),binary,*cmd],stdout=subprocess.DEVNULL,stderr=subprocess.PIPE,env=env,timeout=120)
                        if r.returncode: raise RuntimeError(f"RSS {name} {version}: {r.stderr.decode(errors='replace')[:300]}")
                        rss.append(int(rss_file.read_text().strip()))
                    data["scenarios"][name][version]["peakRssKiBSamples"]=rss
                    data["scenarios"][name][version]["peakRssKiBMedian"]=statistics.median(rss)
            print(name, {k:round(q(v,95),3) for k,v in raw.items()},flush=True)
    Path(args.output).write_text(json.dumps(data,ensure_ascii=False,indent=2)+"\n")
if __name__=="__main__":main()
