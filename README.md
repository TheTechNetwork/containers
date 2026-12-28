# containers

Container images for TheTechNetwork's self-hosted GitHub Actions runners, following [home-operations/containers](https://github.com/home-operations/containers).

| Image                                                                          | What it is                                                                                                                                                                                                                                                                                            |
| ------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [`ghcr.io/thetechnetwork/actions-runner`](apps/actions-runner/Dockerfile)      | home-operations' runner image (GitHub's runner plus `gh`, `yq` and Homebrew) with `node` (also in the tool cache, where `actions/setup-node` looks), Chrome and `shellcheck` added, `/home/runner` set to 755 and `/usr/local/bin` writable by the runner. Used by the scale sets in [actions-runner-cluster](https://github.com/TheTechNetwork/actions-runner-cluster). |
| [`ghcr.io/thetechnetwork/arc-queue-exporter`](apps/arc-queue-exporter/main.go) | Lists the GitHub Actions jobs waiting for our runner scale sets as Prometheus metrics, for the queue panel on arcdash. Go standard library only; needs the GitHub App's Actions: Read permission.                                                                                                     |

Each image lives in `apps/<name>/Dockerfile`. A push to `main` that changes an app builds it on GitHub's runners and pushes it to `ghcr.io/thetechnetwork/<name>`, tagged with its version (`apps/<name>/VERSION`, or else the version in its `FROM` line) and that version plus the commit. Run the `Release` workflow by hand to rebuild one. Pull requests are not built, because the job pushes the images it builds.

Renovate keeps the base images and the versions in `# renovate:` comments up to date; install the [Renovate app](https://github.com/apps/renovate) on this repo for it to run.
