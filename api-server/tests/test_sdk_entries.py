"""Checks the data in sdks/: the fields every SDK entry needs, and the
SDK-owned fields against the schema that Craft validates SDK metadata with."""

import json
import os
from collections import defaultdict

import pytest
from jsonschema import Draft7Validator

from apiserver import PackageInfo, Registry

REGISTRY = Registry()
SDKS = REGISTRY.get_sdks(strict=True)

with open(os.path.join(REGISTRY.path, "schemas", "sdk-metadata.schema.json")) as f:
    SCHEMA = json.load(f)

# Fields that Craft sets on every release, outside the SDK-owned metadata.
RELEASE_FIELDS = ("canonical", "version", "repo_url")


def test_schema_is_valid() -> None:
    Draft7Validator.check_schema(SCHEMA)


@pytest.mark.parametrize("sdk_id", sorted(SDKS))
def test_entry_has_release_fields(sdk_id: str) -> None:
    entry = SDKS[sdk_id].to_json()

    assert [f for f in RELEASE_FIELDS if not entry.get(f)] == []


@pytest.mark.parametrize("sdk_id", sorted(SDKS))
def test_entry_matches_metadata_schema(sdk_id: str) -> None:
    entry = SDKS[sdk_id].to_json()
    metadata = {k: v for k, v in entry.items() if k in SCHEMA["properties"]}

    errors = [e.message for e in Draft7Validator(SCHEMA).iter_errors(metadata)]
    assert errors == []


def test_each_platform_has_one_sdk() -> None:
    # SDK IDs that share a package share its platforms, so count packages.
    packages: dict[str, set[str]] = defaultdict(set)
    for pkg in SDKS.values():
        for platform in pkg.to_json()["platforms"]:
            packages[platform].add(pkg.canonical)

    assert {p: sorted(c) for p, c in packages.items() if len(c) > 1} == {}


def test_platforms_without_sdk_are_not_listed_by_an_sdk() -> None:
    listed = {p for pkg in SDKS.values() for p in pkg.to_json()["platforms"]}

    assert sorted(listed & set(REGISTRY.get_platforms_without_sdk())) == []


def test_schema_rejects_unknown_fields() -> None:
    metadata = {"name": "X", "main_docs_url": "https://docs.sentry.io/", "nmae": "X"}

    assert not Draft7Validator(SCHEMA).is_valid(metadata)


def test_with_platforms_defaults_to_empty() -> None:
    pkg = PackageInfo(REGISTRY, {"canonical": "npm:x", "version": "1.0.0"})

    assert REGISTRY._with_platforms(pkg).to_json()["platforms"] == []
