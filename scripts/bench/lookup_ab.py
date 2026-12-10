#!/usr/bin/env python3
"""Compare full FIG query and scoped lookup in the same GoFig build."""
import argparse
import hashlib
import json
import os
import pathlib
import statistics
import subprocess
import tempfile
import time

def sha(path):
    with open(path,"rb") as f:
        return hashlib.file_digest(f,"sha256").hexdigest()

def main():
    p=argparse.ArgumentParser()
    p.add_argument("--binary",required=True)
    p.add_argument("--fixture-root",default="testdata/fixtures")
    p.add_argument("--output",required=True)
    p.add_argument("--commit",required=True)
    p.add_argument("--large-samples",type=int,default=20)
    p.add_argument("--small-samples",type=int,default=100)
    p.add_argument("--gomaxprocs",type=int,default=4)
    a=p.parse_args()
    if not 1<=a.large_samples<=100 or not 1<=a.small_samples<=1000 or a.gomaxprocs<1:
        p.error("invalid sample count or GOMAXPROCS")
    binary=str(pathlib.Path(a.binary).resolve())
    root=pathlib.Path(a.fixture_root)
    env=dict(os.environ,GOMAXPROCS=str(a.gomaxprocs))
    data={"schemaVersion":1,"method":"same binary; independent alternating full query/scoped lookup; compare selected JSON and live node count; 2 warmups; GNU time process peak RSS; warm OS cache","commit":a.commit,"binarySha256":sha(binary),"GOMAXPROCS":a.gomaxprocs,"cpuAffinity":sorted(os.sched_getaffinity(0)) if hasattr(os,"sched_getaffinity") else None,"fixtures":{}}
    with tempfile.TemporaryDirectory() as td:
        rss=pathlib.Path(td)/"rss"
        for name,n in [("slots",a.small_samples),("gold-preview",a.small_samples),("material3",a.large_samples),("nuxtui",a.large_samples)]:
            f=root/(name+".fig")
            if not f.is_file():
                data["fixtures"][name]={"status":"blocked_missing_fixture"}
                pathlib.Path(a.output).write_text(json.dumps(data,indent=2)+"\n")
                continue
            info=json.loads(subprocess.check_output([binary,"inspect","--input",str(f)],env=env,timeout=120))
            target=info["pages"][0]["id"]
            samples={k:[] for k in ["query","lookup"]}
            expected=None
            for i in range(n+2):
                for k in (list(samples) if i%2==0 else list(reversed(samples))):
                    start=time.perf_counter_ns()
                    response=json.loads(subprocess.check_output(["/usr/bin/time","-f","%M","-o",str(rss),binary,k,"--input",str(f),"--id",target],env=env,timeout=120))
                    elapsed=(time.perf_counter_ns()-start)/1e6
                    selected=response["nodes"][0] if k=="query" else response["node"]
                    pair=(selected,response["nodeCount"])
                    if expected is None: expected=pair
                    if pair!=expected: raise RuntimeError(f"{name}: selected result differs")
                    if k=="lookup" and response["validationScope"]!="fig-structure-and-selected-layer": raise RuntimeError("unexpected scope")
                    if i>=2:samples[k].append({"ms":elapsed,"rssKiB":int(rss.read_text().strip())})
            stats={k:{"p50Ms":statistics.median(x["ms"] for x in v),"p95Ms":sorted(x["ms"] for x in v)[(95*len(v)+99)//100-1],"peakRssKiBMedian":statistics.median(x["rssKiB"] for x in v),"samples":v} for k,v in samples.items()}
            data["fixtures"][name]={"sha256":sha(f),"target":target,"versions":stats}
            print(name,{k:(round(v["p50Ms"],2),round(v["p95Ms"],2),v["peakRssKiBMedian"]) for k,v in stats.items()},flush=True)
            pathlib.Path(a.output).write_text(json.dumps(data,indent=2)+"\n")

if __name__=="__main__":
    main()
