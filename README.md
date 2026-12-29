# clone

<br/>
<p align="center">
  <a href="https://ci.crowci.dev/repos/25" target="_blank">
    <img src="https://ci.crowci.dev/api/v1/badges/25/status.svg" alt="status-badge" />
  </a>
<a href="https://codefloe.com/crow-plugins/clone/releases" title="Latest release">
  <img src="https://img.shields.io/gitea/v/release/crow-plugins/clone?gitea_url=https%3A%2F%2Fcodefloe.com" alt="Latest release">
</a>
  <a href="https://opensource.org/licenses/Apache-2.0" title="License: Apache-2.0">
    <img src="https://img.shields.io/badge/License-Apache%202.0-blue.svg" alt="License: Apache-2.0">
  </a>
</p>
<br/>

Crow CI plugin to clone `git` repositories.

## Build

Build the binary with the following command:

```sh
just build
```

## Container

Build the Container image with the following command:

```console
docker buildx build \
  --label org.label-schema.build-date=$(date -u +"%Y-%m-%dT%H:%M:%SZ") \
  --label org.label-schema.vcs-ref=$(git rev-parse --short HEAD) \
  --platform <platform> --output type=docker \
  --file Containerfile --tag <username>/clone:<tag> .
```

Build and push the multi-platform `dev` image to the Codefloe and Codeberg registries:

```sh
just image-dev-push
```

Set `DEV_IMAGE_REPOSITORIES` to a comma-separated repository list or `DEV_IMAGE_PLATFORMS` to a comma-separated platform list to override the defaults.

## Configuration

Crow passes clone settings to the plugin as `PLUGIN_*` environment variables.

The plugin also consumes standard `CI_*` values supplied by the pipeline runtime.

[`plugin.yaml`](plugin.yaml) declares the settings for Crow, which checks a step's settings against it.
A test fails when the file and the plugin's flags disagree.

### Repository and checkout

| Setting              | Environment                                       | Description                                                                |
| -------------------- | ------------------------------------------------- | -------------------------------------------------------------------------- |
| `remote`             | `PLUGIN_REMOTE`, `CI_REPO_CLONE_URL`              | Sets the HTTPS clone URL.                                                  |
| `remote_ssh`         | `PLUGIN_REMOTE_SSH`, `CI_REPO_CLONE_SSH_URL`      | Sets the SSH clone URL used with `use_ssh`.                                |
| `path`               | `PLUGIN_PATH`, `CI_WORKSPACE`                     | Sets the required workspace path.                                          |
| `sha`                | `PLUGIN_SHA`, `CI_COMMIT_SHA`                     | Sets the commit to fetch and check out.                                    |
| `ref`                | `PLUGIN_REF`                                      | Fetches and checks out a Git ref with the highest checkout precedence.     |
| `branch`             | `PLUGIN_BRANCH`                                   | Explicitly fetches and checks out a branch instead of the pipeline commit. |
| `object_format`      | `PLUGIN_OBJECT_FORMAT`                            | Selects `sha1` or `sha256` for repository initialization.                  |
| `depth`              | `PLUGIN_DEPTH`                                    | Sets the fetch depth when partial cloning is disabled.                     |
| `tags`               | `PLUGIN_TAGS`                                     | Fetches tags and disables partial cloning.                                 |
| `partial`            | `PLUGIN_PARTIAL`                                  | Enables a depth-one tree-filtered partial clone and defaults to `true`.    |
| `merge_pull_request` | `PLUGIN_MERGE_PULL_REQUEST`                       | Creates a synthetic merge commit for pull request pipelines.               |
| `target_branch`      | `PLUGIN_TARGET_BRANCH`, `CI_COMMIT_TARGET_BRANCH` | Sets the target branch used by `merge_pull_request`.                       |
| `safe_directory`     | `PLUGIN_SAFE_DIRECTORY`, `CI_WORKSPACE`           | Sets Git's global `safe.directory` value and defaults to the workspace.    |
| `home`               | `PLUGIN_HOME`                                     | Sets the home directory used for Git configuration and credentials.        |

Checkout precedence is `ref`, an explicitly configured `branch`, a short commit with its branch, and finally a full commit hash.

`CI_COMMIT_BRANCH` and `CI_REPO_DEFAULT_BRANCH` are branch fallbacks and do not override a pipeline commit.

`merge_pull_request` defaults to `false`.
When enabled, it requires a `pull_request` event and a target branch, disables shallow and partial fetching, checks out the source commit, and merges `refs/remotes/origin/<target_branch>` into it with a deterministic CI identity.
An explicit `ref` checkout cannot be combined with pull request merging.
Merge conflicts fail the clone step and retain Git's conflict diagnostics in the log.

### Authentication and TLS

| Setting           | Environment                                       | Description                                                      |
| ----------------- | ------------------------------------------------- | ---------------------------------------------------------------- |
| `use_ssh`         | `PLUGIN_USE_SSH`                                  | Uses the SSH clone URL instead of HTTPS.                         |
| `ssh_key`         | `PLUGIN_SSH_KEY`                                  | Sets the path to an SSH private key.                             |
| `ssh_key_raw`     | `PLUGIN_SSH_KEY_RAW`                              | Accepts a base64-encoded SSH private key through a secret.       |
| `skip_verify`     | `PLUGIN_SKIP_VERIFY`                              | Disables HTTPS certificate verification.                         |
| `custom_cert`     | `PLUGIN_CUSTOM_SSL_PATH`, `PLUGIN_CUSTOM_SSL_URL` | Sets a custom CA certificate path or URL.                        |
| `custom_cert_raw` | `PLUGIN_CUSTOM_CERT_RAW`                          | Accepts a base64-encoded custom CA certificate through a secret. |

HTTPS credentials are written to a permission-restricted `.netrc` file from `CI_NETRC_MACHINE`, `CI_NETRC_USERNAME`, and `CI_NETRC_PASSWORD`.

Inline certificates and SSH keys are limited to 1 MiB, written to unique `0600` temporary files, and removed after cloning.

Path and inline variants of the same credential cannot be configured together.

Downloaded certificates must return a successful HTTP status within 30 seconds and cannot exceed 1 MiB.

### Submodules and Git LFS

| Setting                   | Environment                                                         | Description                                                                                  |
| ------------------------- | ------------------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| `recursive`               | `PLUGIN_RECURSIVE`                                                  | Initializes recursive submodules and defaults to `true`.                                     |
| `submodule_override`      | `PLUGIN_SUBMODULE_OVERRIDE`                                         | Accepts a JSON map from submodule paths to replacement URLs.                                 |
| `submodule_update_remote` | `PLUGIN_SUBMODULES_UPDATE_REMOTE`, `PLUGIN_SUBMODULE_UPDATE_REMOTE` | Updates submodules to their remote-tracking revisions.                                       |
| `submodule_partial`       | `PLUGIN_SUBMODULES_PARTIAL`, `PLUGIN_SUBMODULE_PARTIAL`             | Uses shallow submodule clones and defaults to `true`.                                        |
| `lfs`                     | `PLUGIN_LFS`                                                        | Retrieves Git LFS content in the repository and recursive submodules and defaults to `true`. |
| `lfs_cache_dir`           | `PLUGIN_LFS_CACHE_DIR`                                              | Sets the Git LFS storage directory (`lfs.storage`) for the repository and submodules.        |

`lfs_cache_dir` defaults to each repository's `.git/lfs` directory.
Set an absolute path on a persistent volume to reuse LFS objects across pipelines; Git LFS stores its objects and logs below this directory.

Nested submodule overrides can use a complete path such as `parent/other_dir/nested`.

The plugin registers each relative suffix so recursive Git processes can resolve the override.

### Retry behavior

| Setting            | Environment       | Description                                                                   |
| ------------------ | ----------------- | ----------------------------------------------------------------------------- |
| `backoff`          | `PLUGIN_BACKOFF`  | Sets the delay before the first transient retry and defaults to five seconds. |
| `backoff_attempts` | `PLUGIN_ATTEMPTS` | Sets the number of retry attempts and defaults to five.                       |

Retries apply to transient failures: a remote ref that cannot be found yet, HTTP 429 and 5xx responses, dropped or refused connections, timeouts and DNS resolution errors.
The delay doubles with every attempt, is capped at two minutes and carries up to 20% random jitter, so the defaults wait about 2.5 minutes in total before giving up.
Authentication failures, HTTP 401, 403 and 404 responses and missing repositories are never retried.

Setting `backoff_attempts` to zero disables retries without hiding the original command failure.

## Examples

Use an explicit branch checkout:

```yaml
clone:
  git:
    settings:
      branch: gh-pages
```

Use an inline SSH key supplied through a secret:

```yaml
clone:
  git:
    settings:
      use_ssh: true
      ssh_key_raw:
        from_secret: clone_ssh_key_base64
```

Override nested submodule URLs:

```yaml
clone:
  git:
    settings:
      submodule_override:
        parent/other_dir/nested: https://forge.example.com/team/nested.git
```
