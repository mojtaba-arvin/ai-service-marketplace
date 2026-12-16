#!/usr/bin/env python3
"""Classify changed Flutter app paths for the dedicated CI verification lane."""
from __future__ import annotations

import argparse
import sys
from pathlib import PurePosixPath


APPS = ("mobile-customer", "mobile-pro")


def classify(paths: list[str]) -> dict[str, bool]:
    result = {app: False for app in APPS}
    for raw in paths:
        path = raw.strip()
        if not path or path.startswith("/") or ".." in PurePosixPath(path).parts:
            continue
        parts = PurePosixPath(path).parts
        if len(parts) < 3 or parts[0] != "apps" or parts[1] not in result:
            continue
        if len(parts) == 3 and parts[2].lower() in {"readme.md", ".gitkeep"}:
            continue
        result[parts[1]] = True
    return result


def self_test() -> None:
    cases = [
        (["README.md", "apps/mobile-customer/README.md"], {"mobile-customer": False, "mobile-pro": False}),
        (["apps/mobile-customer/pubspec.yaml"], {"mobile-customer": True, "mobile-pro": False}),
        (["apps/mobile-customer/lib/main.dart"], {"mobile-customer": True, "mobile-pro": False}),
        (["apps/mobile-pro/test/widget_test.dart"], {"mobile-customer": False, "mobile-pro": True}),
        (["apps/mobile-pro/.metadata"], {"mobile-customer": False, "mobile-pro": True}),
        (["apps/mobile-customer/README.md", "apps/mobile-pro/README.md"], {"mobile-customer": False, "mobile-pro": False}),
        (["apps/mobile-customer/../../secrets.txt"], {"mobile-customer": False, "mobile-pro": False}),
    ]
    for paths, expected in cases:
        actual = classify(paths)
        if actual != expected:
            raise AssertionError(f"classify({paths!r}) = {actual!r}, want {expected!r}")
    print("mobile path classifier self-test passed")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--self-test", action="store_true")
    args = parser.parse_args()
    if args.self_test:
        self_test()
        return 0
    paths = [line.rstrip("\n") for line in sys.stdin]
    result = classify(paths)
    print(f"mobile_customer={str(result['mobile-customer']).lower()}")
    print(f"mobile_pro={str(result['mobile-pro']).lower()}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
