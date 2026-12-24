"""Compare the tunnel benchmarks of two test binaries and warn about a slowdown."""
import argparse
import os
from pathlib import Path
import re
import statistics
import subprocess

RESULT = re.compile(r"^BenchmarkTunnel(\w+?)(?:-\d+)?\s.*?([\d.]+) MB/s", re.M)


def measure(binary, chunks):
    output = subprocess.run(
        [str(binary.resolve()), "-test.run=^$", "-test.bench=^BenchmarkTunnel", f"-test.benchtime={chunks}x", "-test.timeout=2m"],
        capture_output=True, text=True, timeout=150)
    speeds = {name: float(value) * 8 for name, value in RESULT.findall(output.stdout)}
    if output.returncode or set(speeds) != {"Download", "Upload"}:
        raise SystemExit(f"{binary.name} failed:\n{output.stdout}{output.stderr}")
    return speeds


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("base", type=Path)
    parser.add_argument("change", type=Path)
    parser.add_argument("--rounds", type=int, default=10)
    parser.add_argument("--chunks", type=int, default=8192, help="64 KiB chunks per direction and run")
    parser.add_argument("--warn-percent", type=float, default=10)
    args = parser.parse_args()
    results = {"base": [], "change": []}
    for index in range(args.rounds):
        # Alternate the order so that a slow moment on the machine affects both.
        order = [("base", args.base), ("change", args.change)]
        for name, binary in order if index % 2 == 0 else reversed(order):
            results[name].append(measure(binary, args.chunks))
    lines = ["| Direction | Base | This change | Difference | Slower rounds | Base range |", "| --- | --- | --- | --- | --- | --- |"]
    warnings = []
    for direction in ("Download", "Upload"):
        base = [run[direction] for run in results["base"]]
        change = [run[direction] for run in results["change"]]
        percent = (statistics.median(after / before for before, after in zip(base, change)) - 1) * 100
        slower = sum(after < before for before, after in zip(base, change))
        lines.append(f"| {direction} | {statistics.median(base):.0f} Mbps | {statistics.median(change):.0f} Mbps | {percent:+.1f}% | {slower}/{args.rounds} | {min(base):.0f}-{max(base):.0f} |")
        # One busy moment can move a median, so nearly every round must agree.
        if percent < -args.warn_percent and slower >= args.rounds - 1:
            warnings.append(f"{direction} through the relay was {-percent:.0f}% slower than the base. Check it on a phone before merging.")
    report = "\n".join(lines) + "\n\nMedian loopback results with a simulated phone; the difference is the median over paired rounds. USB, Android and Internet speed are not measured.\n"
    print(report)
    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(summary, "a", encoding="utf-8") as file:
            file.write("## Relay speed\n\n" + report)
    for warning in warnings:
        print(f"::warning title=Relay speed::{warning}")


if __name__ == "__main__":
    main()
