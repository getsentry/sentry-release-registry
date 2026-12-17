from unittest import mock

import pytest
from flask.testing import FlaskClient


def test_caching_disabled(client):
    assert client.application.config["CACHE_ENABLED"] is False


def test_route_root_not_found(client):
    response = client.get("/")

    assert response.status_code == 404


@pytest.mark.parametrize(
    "sdks_url",
    [
        "/sdks",
        "/sdks?strict=1",
    ],
    ids=["non_strict", "strict"],
)
def test_route_sdks(client, sdks_url):
    response = client.get(sdks_url)

    assert response.status_code == 200
    data = response.get_json()
    assert data["sentry.python"]["canonical"] == "pypi:sentry-sdk"
    # ":" should work properly as a separator
    assert data["sentry.java"]["canonical"] == "maven:io.sentry:sentry"


def test_routes_sdk_single_latest(client):
    response = client.get("/sdks/sentry.python/latest")

    assert response.status_code == 200
    data = response.get_json()
    assert data["canonical"] == "pypi:sentry-sdk"
    assert "python-django" in data["platforms"]


def test_route_sdks_platforms(client: FlaskClient) -> None:
    data = client.get("/sdks").get_json()

    assert "python-fastapi" in data["sentry.python"]["platforms"]
    # An SDK that sets up no platform on its own lists none.
    assert data["sentry.java.okhttp"]["platforms"] == []


def test_route_platforms(client: FlaskClient) -> None:
    response = client.get("/platforms")

    assert response.status_code == 200
    data = response.get_json()
    assert data["python-django"]["sdk"] == "sentry.python"
    assert data["python-django"]["latest"]["canonical"] == "pypi:sentry-sdk"
    assert data["minidump"] == {"sdk": None, "latest": None}
    # Of two SDK IDs that share a package, the platform names the shorter one.
    assert data["powershell"]["sdk"] == "sentry.powershell"


def test_route_sdk_includes(client: FlaskClient) -> None:
    sdks = client.get("/sdks").get_json()

    # Direct dependencies on other registry packages.
    assert {"sentry.javascript.cloudflare", "sentry.javascript.node"} <= set(
        sdks["sentry.javascript.sveltekit"]["includes"]
    )
    # Dependencies of dependencies: Sentry.AspNetCore gets Sentry through
    # Sentry.Extensions.Logging.
    assert "sentry.dotnet" in sdks["sentry.dotnet.aspnetcore"]["includes"]
    # An `includes` in the entry replaces its dependencies.
    assert "sentry.cocoa" in sdks["sentry.javascript.react-native"]["includes"]
    assert "sentry.javascript.cloudflare" not in sdks["sentry.javascript.astro"]["includes"]
    assert sdks["sentry.python"]["includes"] == []

    single = client.get("/sdks/sentry.dotnet.aspnetcore/latest").get_json()
    assert single["includes"] == sdks["sentry.dotnet.aspnetcore"]["includes"]


def test_route_platforms_hono_uses_runtime_sdk(client: FlaskClient) -> None:
    data = client.get("/platforms").get_json()

    assert data["node-hono"]["sdk"] == "sentry.javascript.node"
    assert "includes" in data["node-hono"]["latest"]


def test_platforms_name_existing_sdks(client: FlaskClient) -> None:
    sdks = client.get("/sdks?strict=1").get_json()
    platforms = client.get("/platforms").get_json()

    unknown = {
        platform: info["sdk"]
        for platform, info in platforms.items()
        if info["sdk"] is not None and info["sdk"] not in sdks
    }
    assert unknown == {}


@pytest.mark.parametrize(
    "packages_url",
    [
        "/packages",
        "/packages?strict=1",
    ],
    ids=["non_strict", "strict"],
)
def test_route_packages(client, packages_url):
    response = client.get(packages_url)

    assert response.status_code == 200
    data = response.get_json()
    assert data["pypi:sentry-sdk"]["canonical"] == "pypi:sentry-sdk"
    # ":" should work properly as a separator
    assert data["maven:io.sentry:sentry"]["canonical"] == "maven:io.sentry:sentry"


def test_route_apps(client):
    response = client.get("/apps")

    assert response.status_code == 200
    data = response.get_json()
    assert data["sentry-cli"]


def test_download_app(client):
    response = client.get(
        "/apps/sentry-cli/2.0.0?response=download&platform=windows&arch=x86-64&package=sentry-cli"
    )

    assert response.status_code == 302
    assert (
        response.headers["digest"]
        == "sha256=XH6zBy7cSQHQIJUVWw0bMMADxTsl5KoN0hsx5RDBveI="
    )
    assert (
        response.headers["location"]
        == "https://downloads.sentry-cdn.com/sentry-cli/2.0.0/sentry-cli-Windows-x86_64.exe"
    )


@pytest.mark.parametrize(
    ("platform", "arch", "filename"),
    [
        ("Linux", "x86_64", "sentry-linux-x64"),
        ("Linux", "amd64", "sentry-linux-x64"),
        ("Linux", "aarch64", "sentry-linux-arm64"),
        ("linux", "arm64", "sentry-linux-arm64"),
        ("Darwin", "x86_64", "sentry-darwin-x64"),
        ("Darwin", "arm64", "sentry-darwin-arm64"),
        ("Darwin", "universal", "sentry-darwin-x64"),
        ("Windows", "x86_64", "sentry-windows-x64.exe"),
        ("Windows", "aarch64", "sentry-windows-arm64.exe"),
    ],
)
def test_download_app_legacy_package_name(
    client: FlaskClient, platform: str, arch: str, filename: str
) -> None:
    response = client.get(
        f"/apps/sentry-cli/4.1.0?response=download&platform={platform}&arch={arch}&package=sentry-cli"
    )

    assert response.status_code == 302
    assert response.headers["digest"].startswith("sha256=")
    assert (
        response.headers["location"]
        == f"https://downloads.sentry-cdn.com/sentry-cli/4.1.0/{filename}"
    )


@pytest.mark.parametrize(
    ("platform", "arch"),
    [("Linux", "i686"), ("Linux", "armv7"), ("Windows", "i686")],
)
def test_download_app_legacy_package_name_no_build(
    client: FlaskClient, platform: str, arch: str
) -> None:
    response = client.get(
        f"/apps/sentry-cli/4.1.0?response=download&platform={platform}&arch={arch}&package=sentry-cli"
    )

    assert response.status_code == 404


def test_download_app_legacy_package_name_keeps_v3_files(
    client: FlaskClient,
) -> None:
    response = client.get(
        "/apps/sentry-cli/3.8.2?response=download&platform=Linux&arch=x86_64&package=sentry-cli"
    )

    assert response.status_code == 302
    assert (
        response.headers["location"]
        == "https://downloads.sentry-cdn.com/sentry-cli/3.8.2/sentry-cli-Linux-x86_64"
    )


def test_route_marketing_slugs(client):
    response = client.get("/marketing-slugs")

    assert response.status_code == 200
    data = response.get_json()
    assert "browser" in data["slugs"]


def test_healthcheck(client):
    response = client.get("/healthz")

    assert response.status_code == 200
    assert response.data == b"ok\n"


def test_route_sdk_versions_with_colon_canonical(client: FlaskClient) -> None:
    response = client.get("/sdks/sentry.java/versions")

    assert response.status_code == 200
    data = response.get_json()
    assert data["latest"]["canonical"] == "maven:io.sentry:sentry"
    assert data["latest"]["version"] in data["versions"]


@pytest.mark.parametrize(
    "url",
    [
        "/apps/sentry-cli/does-not-exist",
        "/sdks/sentry.python/does-not-exist",
        "/sdks/does-not-exist/latest",
        "/packages/npm:does-not-exist/latest",
    ],
)
def test_route_missing_file_not_reported(client: FlaskClient, url: str) -> None:
    with mock.patch("sentry_sdk.capture_exception") as capture_exception:
        response = client.get(url)

    assert response.status_code == 404
    capture_exception.assert_not_called()


@pytest.mark.parametrize(
    "url",
    [
        "/apps/sentry-cli%00/latest",
        "/apps/../latest",
        "/packages/:foo/latest",
        "/packages/npm:sentry/../../../etc/latest",
        "/packages/npm:/etc/versions",
    ],
)
def test_route_invalid_path_not_found(client: FlaskClient, url: str) -> None:
    response = client.get(url)

    assert response.status_code == 404
