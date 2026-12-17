"""Checks the data in sdks/: the fields every SDK entry needs, and the
SDK-owned fields against the schema that Craft validates SDK metadata with."""

import json
import os
from collections import defaultdict

import pytest
from jsonschema import Draft7Validator

from apiserver import PackageInfo, Registry

REGISTRY = Registry()
SDKS = REGISTRY._read_sdks(strict=True)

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
        for platform in pkg.to_json().get("platforms", []):
            packages[platform].add(pkg.canonical)

    assert {p: sorted(c) for p, c in packages.items() if len(c) > 1} == {}


def test_platforms_without_sdk_are_not_listed_by_an_sdk() -> None:
    listed = {p for pkg in SDKS.values() for p in pkg.to_json().get("platforms", [])}

    assert sorted(listed & set(REGISTRY.get_platforms_without_sdk())) == []


def test_schema_rejects_unknown_fields() -> None:
    metadata = {"name": "X", "main_docs_url": "https://docs.sentry.io/", "nmae": "X"}

    assert not Draft7Validator(SCHEMA).is_valid(metadata)


@pytest.mark.parametrize("sdk_id", sorted(SDKS))
def test_dependencies_are_other_registry_packages(sdk_id: str) -> None:
    pkg = SDKS[sdk_id]
    dependencies = pkg.to_json().get("dependencies", [])

    assert [
        c for c in dependencies if c == pkg.canonical or REGISTRY.get_package(c) is None
    ] == []


@pytest.mark.parametrize("sdk_id", sorted(SDKS))
def test_includes_name_sdks(sdk_id: str) -> None:
    includes = SDKS[sdk_id].to_json().get("includes", [])

    assert [i for i in includes if i not in SDKS] == []


def _pkg(canonical: str, **fields: object) -> PackageInfo:
    return PackageInfo(REGISTRY, {"canonical": canonical, "version": "1.0.0", **fields})


def test_sdk_fields() -> None:
    sdks = {
        "sentry.a": _pkg("npm:a", dependencies=["npm:b", "npm:unknown"]),
        "sentry.b": _pkg("npm:b", dependencies=["npm:c"]),
        "sentry.c": _pkg("npm:c", dependencies=["npm:a"]),
        "sentry.d": _pkg("npm:d", dependencies=["npm:b"], includes=["sentry.c"]),
    }

    def fields(sdk_id: str) -> dict[str, object]:
        data = REGISTRY._with_sdk_fields(sdks[sdk_id], sdks).to_json()
        return {"platforms": data["platforms"], "includes": data["includes"]}

    # Dependencies of dependencies count; the package itself and packages
    # without an SDK don't.
    assert fields("sentry.a") == {"platforms": [], "includes": ["sentry.b", "sentry.c"]}
    # `includes` replaces the dependencies.
    assert fields("sentry.d")["includes"] == ["sentry.a", "sentry.b", "sentry.c"]
