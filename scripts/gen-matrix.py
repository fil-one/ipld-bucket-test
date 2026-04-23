#!/usr/bin/env python3
"""Generate a benchmark scenario matrix as YAML.

The matrix dimension is {backend × profile × operation × latency × cache}.
Mode `full` enumerates every cell; `reduced` keeps only the network-latency
dimension and {no-cache, large-cache} — used at 1M+ scale where the full
matrix would take hours.

Usage:
    python3 scripts/gen-matrix.py --scale 100000 --mode full > configs/full-matrix-small.yaml
    python3 scripts/gen-matrix.py --scale 1000000 --mode reduced > configs/reduced-1m.yaml
    python3 scripts/gen-matrix.py --scale 10000000 --mode reduced > configs/reduced-10m.yaml
"""

import argparse
import itertools


BACKENDS = ["pail", "mst"]
PROFILES = ["nested-s3", "flattened"]
OPS = ["get", "list", "put"]
# 1000/100/1000 samples: sufficient for stable p50/p99 without multiplying
# per-scenario runtime by Pail's O(L) fetch depth under simulated latency.
# PUT at 1000 was a deliberate cut from the brief's 10k — the harness measures
# per-op latency distribution, not write-throughput saturation.
OP_SAMPLES = {"get": 1000, "list": 100, "put": 1000}

# sim_net: 1ms base + 0-1ms uniform jitter = 1-2ms per fetch, mean ~1.5ms.
# Represents fast same-AZ blob storage (real R2/S3 same-region is ~1-5ms).
_SIM_NET = {
    "read_base_ms": 1.0,
    "read_jitter_ms": 1.0,
    "write_base_ms": 1.0,
    "write_jitter_ms": 1.0,
    "distribution": "uniform",
}

LATENCIES_FULL = [
    (
        "zero",
        {
            "read_base_ms": 0,
            "read_jitter_ms": 0,
            "write_base_ms": 0,
            "write_jitter_ms": 0,
            "distribution": "constant",
        },
    ),
    ("sim_net", _SIM_NET),
]
LATENCIES_REDUCED = [
    ("sim_net", _SIM_NET),
]
CACHES_FULL = [
    ("none", None),
    ("small", {"target_hit_ratio": 0.5, "size_blocks": 100}),
    ("large", {"target_hit_ratio": 0.9, "size_blocks": 2000}),
]
CACHES_REDUCED = [
    ("none", None),
    ("large", {"target_hit_ratio": 0.9, "size_blocks": 2000}),
]


def main() -> None:
    p = argparse.ArgumentParser()
    p.add_argument("--scale", type=int, required=True)
    p.add_argument("--mode", choices=["full", "reduced"], default="full")
    p.add_argument("--seed", type=int, default=42)
    args = p.parse_args()

    latencies = LATENCIES_FULL if args.mode == "full" else LATENCIES_REDUCED
    caches = CACHES_FULL if args.mode == "full" else CACHES_REDUCED

    print("scenarios:")
    for b, prof, op, (ln, lat), (cn, cache) in itertools.product(
        BACKENDS, PROFILES, OPS, latencies, caches
    ):
        print(f"  - name: {b}-{prof}-{op}-{ln}-{cn}")
        print(f"    backend: {b}")
        print(f"    profile: {prof}")
        print(f"    scale: {args.scale}")
        print(f"    seed: {args.seed}")
        print(f"    operation: {op}")
        print(f"    op_samples: {OP_SAMPLES[op]}")
        print(f"    latency:")
        for k, v in lat.items():
            print(f"      {k}: {v}")
        if cache is not None:
            print(f"    cache:")
            for k, v in cache.items():
                print(f"      {k}: {v}")


if __name__ == "__main__":
    main()
