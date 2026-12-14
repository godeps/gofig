#!/usr/bin/env python3
"""Run every ordinary Go race test locally; shard the expensive prepare suite."""
import argparse
import concurrent.futures
import json
import os
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parent.parent
PREPARE = "github.com/godeps/gofig/prepare"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--go", default="go")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--shards", type=int, default=4)
    parser.add_argument("--procs", type=int, default=4)
    parser.add_argument("--timeout", default="60m")
    parser.add_argument("--require-large-fixtures", action="store_true")
    parser.add_argument("--plan-only", action="store_true",
                        help="compile and enumerate all tests without running them")
    args = parser.parse_args()
    if not 1 <= args.shards <= 8 or not 1 <= args.procs <= 16:
        parser.error("shards must be 1..8 and procs 1..16")
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    if any(output.iterdir()):
        parser.error("output must be an empty directory")
    env = dict(os.environ, GOWORK="off", CGO_ENABLED="1",
               GOMAXPROCS=str(args.procs))
    if args.require_large_fixtures:
        env["GOFIG_TEST_REQUIRE_LARGE_FIXTURES"] = "1"
        subprocess.run(["sha256sum", "-c", "LARGE_FIXTURES_SHA256SUMS"],
                       cwd=ROOT / "testdata", env=env, check=True)
    packages = subprocess.check_output([args.go, "list", "./..."],
                                       cwd=ROOT, env=env, text=True).splitlines()
    if PREPARE not in packages:
        raise RuntimeError("prepare package missing")
    binary = output / "prepare.test"
    subprocess.run([args.go, "test", "-race", "-c", "-o", str(binary), "./prepare"],
                   cwd=ROOT, env=env, check=True)
    names = subprocess.check_output([str(binary), "-test.list", "^Test"],
                                    cwd=ROOT / "prepare", env=env, text=True)
    tests = [s.strip() for s in names.splitlines() if re.fullmatch(r"Test\w+", s.strip())]
    if not tests or len(tests) != len(set(tests)):
        raise RuntimeError("invalid test enumeration")
    groups = [tests[i::args.shards] for i in range(args.shards)]
    groups = [g for g in groups if g]
    plan = {"commit": subprocess.check_output(["git", "rev-parse", "HEAD"],
                                                cwd=ROOT, text=True).strip(),
            "packages": [p for p in packages if p != PREPARE],
            "prepareTests": tests, "prepareShards": groups,
            "largeFixturesRequired": args.require_large_fixtures,
            "planOnly": args.plan_only}
    (output / "plan.json").write_text(json.dumps(plan, indent=2) + "\n")
    print(f"prepare: {len(tests)} tests, {len(groups)} shards", flush=True)
    if args.plan_only:
        print("PLAN ONLY: no tests have run", flush=True)
        return 0

    def execute(name, command, cwd):
        with (output / (name + ".log")).open("w") as log:
            code = subprocess.call(command, cwd=cwd, env=env, stdout=log,
                                   stderr=subprocess.STDOUT)
        return name, code

    # Bound aggregate concurrency: finish non-prepare packages first.
    # Every remaining test in prepare belongs to exactly one named shard.
    results = [execute("packages", [args.go, "test", "-race", "-p", str(args.procs),
                                    "-count=1", "-timeout=" + args.timeout,
                                    *plan["packages"]], ROOT)]
    with concurrent.futures.ThreadPoolExecutor(max_workers=len(groups)) as pool:
        futures = [pool.submit(execute, f"prepare-{i}",
                               [str(binary), "-test.run", "^(" + "|".join(g) + ")$",
                                "-test.count=1", "-test.timeout=" + args.timeout,
                                "-test.v"], ROOT / "prepare")
                   for i, g in enumerate(groups)]
        for future in concurrent.futures.as_completed(futures):
            result = future.result()
            results.append(result)
            print(*result, flush=True)
    (output / "results.json").write_text(json.dumps(dict(results), indent=2) + "\n")
    return 0 if all(code == 0 for _, code in results) else 1


if __name__ == "__main__":
    sys.exit(main())
