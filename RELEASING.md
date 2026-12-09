# Releasing tinysurge-discord

Container images are built and published automatically to GitHub Container Registry (`ghcr.io/scetrov/tinysurge-discord`) by [`.github/workflows/ci.yml`](.github/workflows/ci.yml):

- Pushes to `main` after passing tests and `govulncheck` publish `:main` and `:sha-<short>` multi-architecture (`linux/amd64`, `linux/arm64`) images with build provenance attestations.
- Pushing a signed semantic version tag `vMAJOR.MINOR.PATCH` publishes `:MAJOR.MINOR.PATCH`, `:MAJOR.MINOR`, `:latest`, and `:sha-<short>` to GHCR with build provenance attestations.

## Cutting a versioned release

1. Update [`CHANGELOG.md`](CHANGELOG.md) on `main` and wait for the `CI` workflow to pass on that commit.
2. Fetch `main` and create a signed annotated tag:

```sh
git fetch origin main
sha=$(git rev-parse origin/main)
tag=v0.1.0 # Replace with target SemVer tag

git tag -s -m "tinysurge-discord $tag" "$tag" "$sha"
git verify-tag "$tag"
git push origin "refs/tags/$tag"
```

3. Monitor the tag workflow run and verify the published OCI image attestation:

```sh
gh run list --workflow ci.yml --branch "$tag"
gh attestation verify oci://ghcr.io/scetrov/tinysurge-discord:"${tag#v}" --owner Scetrov
```

4. Create a GitHub Release for `$tag` using the corresponding [`CHANGELOG.md`](CHANGELOG.md) section.
