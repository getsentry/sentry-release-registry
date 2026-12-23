# Sentry Release Registry

This is a meta repository holding release information for Sentry repositories.

It centralizes information that used to be in different locations. It is known
to be used by at least:

- The [SDK docs][sdk-docs]
- The [Sentry Loader for JavaScript][js-loader]
- The [SDK update prompt][sdk-update-prompt] in Sentry event pages

[sdk-docs]: https://github.com/getsentry/sentry-docs/
[js-loader]: https://docs.sentry.io/platforms/javascript/#lazy-loading-sentry
[sdk-update-prompt]: https://github.com/getsentry/sentry/blob/ea791cb482d6f77481beed41e64ccc52ce10bc65/src/sentry/sdk_updates.py

## Layout

- `api-server`: A small web service that services up the contents of this repo
- `apps`: A registry of all binary apps and utilities we distribute
- `bin`: Some utility scripts to maintain the files here
- `packages`: A registry of all packages we publish that we want to collect
  releases of
- `sdks`: Canonical representations of packages that together form an sdk
- `marketing-slugs`: Short names for sdks the docs would use
- `schemas/sdk-metadata.schema.json`: The metadata an SDK repository keeps
  about its SDK, which Craft syncs here on release
- `misc/platforms-without-sdk.json`: Sentry platforms that no SDK here sets up

Some of the information here is maintained as symlinks, so this repo only works
on unix platforms.

## AWS Lambda Layer API

Lambda layers are exposed at `/aws-lambda-layers`; this includes the latest layer
for each runtime (node, python) as well as one entry for each major version (e.g., 
`aws-layer:python` and `aws-layer:python:v2`). All responses are precomputed on start-up
since release-registry is re-deployed every day or so.

SDK versions that publish a lambda layer are available at `/aws-lambda-layers/<runtime>/versions`.
Full data for a specific version is available from `/aws-lambda-layers/<runtime>/<version>`, for
example `/aws-lambda-layers/python/2.67.0` or `/aws-lambda-layers/python/latest`. Each layer includes 
the SDK version, SDK major, runtime, layer name, compatible lambda runtimes, and region-specific layer versions.

## Adding New SDKs

1. Create `packages/<registry>/<package_name>/<exact_version>.json` for each
   version you want to register.

   - `<registry>`: The package index used. Just create a new directory if you
     are missing one. Stick to alphanumeric characters and you should be fine.
   - `<package_name>`: Can be multiple folders, e.g. `@sentry/node`.
   - `<exact_version>`: `0.3.0`, not `0.3` or `0`. Preview versions such as
     `0.3.0-preview2` or `0.3.0-rc2` also work.

2. Add the following contents:

   ```json
   {
     "name": "Name of your platform",
     "canonical": "<registry>:<package_name>",
     "version": "<exact_version>",
     "package_url": "Link to PyPI, RubyGems, npmjs.com",
     "repo_url": "Link to GitHub repo",
     "main_docs_url": "Link to platform page"
   }
   ```

    If your SDK provides API docs, add the `api_docs_url` config as well:

   ```json
   {
     "name": "Name of your platform",
     "canonical": "<registry>:<package_name>",
     "version": "<exact_version>",
     "package_url": "Link to PyPI, RubyGems, npmjs.com",
     "repo_url": "Link to GitHub repo",
     "main_docs_url": "Link to platform page",
     "api_docs_url": "Link to API docs"
   }
   ```

3. `cd sdks && ln -s ../packages/<registry>/<package_name> <sdk_name>`

   - `<sdk_name>`: The same identifier used in the `sdk_info.name` field of the
     event.

     E.g. the Python SDK sends events like this:

     ```json
     {
       "message": "Hello world!",
       ...,
       "sdk_info": {"name": "sentry.python", ...}
     }
     ```

4. Run `make sync-all-links` to fix up symlinks.

## SDK Metadata

An SDK repository owns its SDK's name, docs URLs and platforms. It sets them in
the `metadata` option of Craft's `registry` target, with the fields of
`schemas/sdk-metadata.schema.json`:

```yaml
targets:
  - name: registry
    sdks:
      npm:@sentry/astro:
        metadata:
          platforms:
            - javascript-astro
          includes:
            - sentry.javascript.browser
            - sentry.javascript.node
```

Or it keeps the fields in a JSON file and points `metadata` at the file:

```yaml
targets:
  - name: registry
    sdks:
      pypi:sentry-sdk:
        metadata: sentry-registry.json
```

```json
{
  "$schema": "https://raw.githubusercontent.com/getsentry/sentry-release-registry/master/schemas/sdk-metadata.schema.json",
  "name": "Python",
  "main_docs_url": "https://docs.sentry.io/platforms/python/",
  "platforms": ["python", "python-django", "python-fastapi"]
}
```

On every release, Craft validates the metadata against the schema in this
repository and writes its fields into the new version's entry. A field that the
metadata leaves out keeps its current value in the registry, and is edited here.
The same goes for every field of an SDK that doesn't set `metadata`.

The tests in `api-server/tests/test_sdk_entries.py` check that every SDK entry
has the fields Craft writes on release (`canonical`, `version`, `repo_url`),
that its SDK-owned fields match the schema, that no platform belongs to two
SDKs, and that `dependencies` and `includes` name packages and SDKs in this
registry.

## Platforms

Each SDK entry lists the Sentry platform IDs it sets up under `platforms`, the
IDs that Sentry's project creation accepts (`GETTING_STARTED_DOCS_PLATFORMS` in
getsentry/sentry). Platforms that no public SDK sets up are in
`misc/platforms-without-sdk.json`. `/platforms` maps every platform to its SDK
and that SDK's latest release, and each SDK in `/sdks` lists its `platforms`.

`bin/check-platforms` fails when the registry's platforms and Sentry's list
disagree. When Sentry adds a platform, add it to the SDK that sets it up.

## Included SDKs

An SDK that depends on another SDK ships it: `@sentry/sveltekit` depends on
`@sentry/cloudflare`, so a SvelteKit app on Cloudflare installs only
`@sentry/sveltekit`. Each SDK in `/sdks`, `/sdks/<id>/<version>` and
`/platforms` lists the SDK IDs it ships under `includes`, including what those
ship in turn.

The list comes from two entry fields:

- `dependencies`: the canonical names of the registry packages that the
  package depends on directly. Optional, peer, test and provided dependencies
  don't count. Craft's `registry` target reads them from the published package
  on each release, for packages on npm, Maven Central, NuGet, RubyGems,
  Packagist and pub.dev.
- `includes`: SDK IDs that replace the SDKs of `dependencies`. Only set it when
  they're wrong: for native SDKs bundled outside the package manager (React
  Native ships sentry-cocoa and sentry-android), or for a dependency that the
  setup guide still installs on its own (Astro on Cloudflare imports
  `@sentry/cloudflare` in app code). SDK repositories set it in their
  metadata.

## Scheduled Checks

The `registry health` workflow runs daily:

- `bin/check-docs-urls` fails when an SDK's `main_docs_url` or `api_docs_url`
  doesn't resolve.
- `bin/check-sdk-repos` warns about getsentry repositories with the `sdk`
  topic that have no SDK entry. It only reports, since a new SDK gets its
  entry on its first release.

## Adding New Apps

1. Create `apps/<app_name>/<exact_version>.json` for each version you want to
   register.

   - `<package_name>`: Can be multiple folders, e.g. `@sentry/node`.
   - `<exact_version>`: `0.3.0`, not `0.3` or `0`. Preview versions such as
     `0.3.0-preview2` or `0.3.0-rc2` also work.

2. Add the following contents:

   ```json
   {
     "name": "Human readable application name",
     "canonical": "app:<app_name>",
     "version": "<exact_version>",
     "repo_url": "Link to GitHub repo",
     "main_docs_url": "Link to docs page",
     "file_urls": {
       "<filename_with_ext>": "https://downloads.sentry-cdn.com/<app_name>/<exact_version>/<filename_with_ext>"
     }
   }
   ```

3. Run `make sync-all-links` to fix up symlinks.

## Releasing

Basically add a new JSON file like above, and run `make sync-all-links` again.
You might want to use [Craft](https://github.com/getsentry/craft) which can do
this for you as part of your release process.
