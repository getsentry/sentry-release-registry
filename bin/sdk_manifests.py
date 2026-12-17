"""Reads the SDK entries of the registry for the scripts in bin/.

Each link in `sdks/` names an SDK and points at a package directory, whose
`latest.json` is the SDK's current entry.
"""

import json
import os
from collections.abc import Iterator
from typing import Any

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def iter_sdk_entries() -> Iterator[tuple[str, dict[str, Any]]]:
    """Yields (SDK ID, latest entry) for each SDK, by ID."""
    sdks_dir = os.path.join(ROOT, "sdks")
    for sdk_id in sorted(os.listdir(sdks_dir)):
        with open(os.path.join(sdks_dir, sdk_id, "latest.json")) as f:
            yield sdk_id, json.load(f)


def load_platforms_without_sdk() -> list[str]:
    with open(os.path.join(ROOT, "misc", "platforms-without-sdk.json")) as f:
        return json.load(f)
