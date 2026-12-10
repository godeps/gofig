#!/usr/bin/env python3
"""Reproducible CLI wall-time samples; no compilation in timed region."""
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

def digest(path):
    h=hashlib.sha256()
    with open(path,"rb") as f:
        for chunk in iter(lambda:f.read(1<<20),b""):
            h.update(chunk)
    return h.hexdigest()

def percentile(samples,p):
    data=sorted(samples)
    return data[max(0,(len(data)*p+99)//100-1)]

def main():
    p=argparse.ArgumentParser()
    p.add_argument("--binary",required=True)
    p.add_argument("--fixture",required=True)
    p.add_argument("--id",required=True,help="valid node ID for rename")
    p.add_argument("--samples",type=int,default=100)
    p.add_argument("--output",required=True)
    p.add_argument("--commit",required=True)
    a=p.parse_args()
    if a.samples<1 or a.samples>10000: p.error("samples must be 1..10000")
    binary=str(Path(a.binary).resolve())
    fixture=str(Path(a.fixture).resolve())
    data={"schemaVersion":1,"commit":a.commit,"binarySha256":digest(binary),
          "environment":{"platform":platform.platform(),"cpuCount":os.cpu_count(),
          "goVersion":subprocess.check_output(["go","version"],text=True).strip(),
          "cpu":next((line.split(":",1)[1].strip() for line in Path("/proc/cpuinfo").read_text().splitlines() if line.startswith("model name")),None) if Path("/proc/cpuinfo").exists() else platform.processor(),
          "cacheMode":"new process, warmed OS page cache; no global cache flush"},
          "fixture":{"name":Path(fixture).name,"sha256":digest(fixture),"bytes":os.path.getsize(fixture)},"scenarios":{}}
    with tempfile.TemporaryDirectory(prefix="gofig-bench-") as directory:
        dest=Path(directory)/"out.fig"
        scenarios={"help":["--help"],"inspect":["inspect","--input",fixture],
                   "renameSave":["rename","--input",fixture,"--id",a.id,"--name","Benchmark changed","--output",str(dest)]}
        for name, args in scenarios.items():
            samples=[]
            for i in range(a.samples+3):
                dest.unlink(missing_ok=True)
                start=time.perf_counter_ns()
                r=subprocess.run([binary,*args],stdout=subprocess.DEVNULL,stderr=subprocess.PIPE,timeout=120)
                elapsed=(time.perf_counter_ns()-start)/1e6
                if r.returncode: raise RuntimeError(f"{name}: {r.returncode}: {r.stderr.decode(errors='replace')[:500]}")
                if i>=3: samples.append(elapsed)
            data["scenarios"][name]={"samplesMs":samples,"p50Ms":statistics.median(samples),"p95Ms":percentile(samples,95),"p99Ms":percentile(samples,99),"status":"pass"}
    Path(a.output).write_text(json.dumps(data,ensure_ascii=False,indent=2)+"\n")
    for name,v in data["scenarios"].items():
        print(f"{name}: p50={v['p50Ms']:.3f} ms p95={v['p95Ms']:.3f} ms")
if __name__=="__main__": main()
