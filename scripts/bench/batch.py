#!/usr/bin/env python3
"""Compare 100 sequential CLI edits with one GoFig transaction."""
import argparse
import json
import hashlib
import os
import statistics
import subprocess
import tempfile
import time
from pathlib import Path

def run(binary,args,env):
    result=subprocess.run([binary,*args],capture_output=True,env=env,timeout=120)
    if result.returncode:raise RuntimeError(result.stderr.decode(errors="replace")[:500])
    return result.stdout
def main():
    p=argparse.ArgumentParser()
    for name in ("baseline","candidate","fixture","id","output"):p.add_argument("--"+name,required=True)
    p.add_argument("--samples",type=int,default=20)
    args=p.parse_args()
    if not 1<=args.samples<=100:p.error("samples must be 1..100")
    env=dict(os.environ,GOMAXPROCS="4")
    fixture=str(Path(args.fixture).resolve())
    binaries={"baseline":str(Path(args.baseline).resolve()),"candidate":str(Path(args.candidate).resolve())}
    timings={k:[] for k in binaries}
    with tempfile.TemporaryDirectory() as td:
        root=Path(td);ops=root/"ops.json"
        operations=[{"op":"rename","id":args.id,"name":f"Batch {i:03d}"} for i in range(100)]
        ops.write_text(json.dumps({"schemaVersion":1,"operations":operations}))
        reference=None
        for i in range(args.samples+2):
            versions=list(binaries) if i%2==0 else list(reversed(binaries))
            for version in versions:
                result=root/f"{version}-result.fig"
                result.unlink(missing_ok=True)
                t=time.perf_counter_ns()
                if version=="candidate":
                    run(binaries[version],["apply","--input",fixture,"--ops",str(ops),"--output",str(result)],env)
                else:
                    current=fixture
                    for j,op in enumerate(operations):
                        dest=result if j==99 else root/f"edit-{j%2}.fig"
                        dest.unlink(missing_ok=True)
                        run(binaries[version],["rename","--input",str(current),"--id",args.id,"--name",op["name"],"--output",str(dest)],env)
                        if current!=fixture:Path(current).unlink()
                        current=dest
                elapsed=(time.perf_counter_ns()-t)/1e6
                row=json.loads(run(binaries["candidate"],["query","--input",str(result),"--id",args.id],env))
                assert row["nodes"][0]["name"]=="Batch 099"
                pages=json.loads(run(binaries["candidate"],["inspect","--input",str(result)],env))
                semantic={"node":row["nodes"][0],"nodeCount":row["nodeCount"],"pages":pages}
                if reference is None:reference=semantic
                if reference!=semantic:raise RuntimeError("batch final semantic summary differs")
                if i>=2:timings[version].append(elapsed)
        report={"schemaVersion":1,"fixture":{"name":Path(fixture).name,"sha256":hashlib.sha256(Path(fixture).read_bytes()).hexdigest()},"operations":100,"samples":args.samples,"method":"fresh processes, alternating versions, two warmups; final node and page summaries checked","results":{}}
        for k,values in timings.items():
            report["results"][k]={"samplesMs":values,"p50Ms":statistics.median(values),"p95Ms":sorted(values)[max(0,(len(values)*95+99)//100-1)]}
        Path(args.output).write_text(json.dumps(report,indent=2)+"\n")
        print({k:round(v["p50Ms"],2) for k,v in report["results"].items()},flush=True)
if __name__=="__main__":main()
