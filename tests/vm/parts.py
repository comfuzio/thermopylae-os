#!/usr/bin/env python3
"""The parts of the VM tests for CI, see tests/vm/parts.
Usage: parts.py          check that every test runs exactly once
       parts.py PART     print the tests of one part"""
import os, re, sys

HERE = os.path.dirname(os.path.abspath(__file__))
# Not in run-all.sh, on purpose: by hand before a release, on arm64 only, or a design.
BY_HAND = {"ha", "release", "uboot", "upgrade"}


def parts(text):
    out = {}
    for line in text.splitlines():
        if line := line.split("#")[0].strip():
            n, tests = line.split(":")
            if int(n) in out: raise SystemExit(f"tests/vm/parts: part {n} is there twice")
            out[int(n)] = tests.split()
    return out


def problems(run_all, split, workflow, files):
    """What is wrong, as a list of sentences."""
    bad, listed = [], re.findall(r"^\s*vm (\w+)", run_all, re.M)
    placed = [t for p in split.values() for t in p]
    for t in sorted(set(listed)):
        if listed.count(t) > 1: bad.append(f"{t} is in run-all.sh {listed.count(t)} times")
        if placed.count(t) != 1: bad.append(f"{t} is in {placed.count(t) or 'no'} parts of tests/vm/parts, not in one")
    bad += [f"{t} is in tests/vm/parts, but not in run-all.sh" for t in sorted(set(placed) - set(listed))]
    bad += [f"part {n} is empty" for n, p in split.items() if not p]
    bad += [f"test_{t}.py is not in run-all.sh" for t in sorted(set(files) - set(listed) - BY_HAND)]
    m = re.search(r"^ +part: \[([\d, ]+)\]", workflow, re.M)
    ran = [int(x) for x in m[1].split(",")] if m else []
    if sorted(ran) != sorted(split): bad.append(f"CI runs the parts {ran}, but there are {sorted(split)}")
    return bad


if __name__ == "__main__":
    read = lambda *p: open(os.path.join(HERE, *p), encoding="utf-8").read()
    split = parts(read("parts"))
    if len(sys.argv) > 1:
        if not split.get(int(sys.argv[1])): raise SystemExit(f"there is no part {sys.argv[1]}")
        print(*split[int(sys.argv[1])])
    else:
        files = [f[5:-3] for f in os.listdir(HERE) if re.fullmatch(r"test_\w+\.py", f)]
        run_all, workflow = read("run-all.sh"), read("../../.github/workflows/build.yml")
        if bad := problems(run_all, split, workflow, files): raise SystemExit("\n".join(bad))
        # And the check itself: it must notice each of these.
        first = split[1][0]
        for name, args in {
            "a test in no part": (run_all, {**split, 1: split[1][1:] + ["x"]}, workflow, files),
            "a test in two parts": (run_all, {**split, 2: split[2] + [first]}, workflow, files),
            "a new test": (run_all + "\nvm new x\n", split, workflow, files),
            "a test twice in run-all.sh": (run_all + f"\nvm {first} x\n", split, workflow, files),
            "a file that nobody runs": (run_all, split, workflow, files + ["new"]),
            "a part that CI does not run": (run_all, {**split, 99: ["x"]}, workflow, files),
        }.items():
            if not problems(*args): raise SystemExit(f"parts.py does not notice {name}")
        print(f"{sum(map(len, split.values()))} VM tests in {len(split)} parts")
