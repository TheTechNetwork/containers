# syntax=docker/dockerfile:1
# home-operations' runner image (GitHub's runner plus gh, yq and Homebrew)
# with the tools jobs here keep needing. Built and pushed by
# .github/workflows/release.yaml to ghcr.io/thetechnetwork/actions-runner.

FROM ghcr.io/home-operations/actions-runner:2.339.1@sha256:134b7ee276b3f4aa1dc2b5284355605110fea03d3517a21d9b14838b1e52a1dc

# renovate: datasource=node-version depName=node
ARG NODE_VERSION=26.15.1

USER root

# build-essential and python3: native npm modules (better-sqlite3 and the
# like) compile at install, as on GitHub's hosted Ubuntu runners.
RUN set -eux; \
    apt-get -qq update; \
    apt-get -qq install -y --no-install-recommends \
        build-essential pkg-config python3 shellcheck xz-utils; \
    rm -rf /var/lib/apt/lists/*

RUN set -eux; \
    cd /tmp; \
    tarball="node-v${NODE_VERSION}-linux-x64.tar.xz"; \
    curl -fsSLO "https://nodejs.org/dist/v${NODE_VERSION}/${tarball}"; \
    curl -fsSL "https://nodejs.org/dist/v${NODE_VERSION}/SHASUMS256.txt" | grep " ${tarball}\$" | sha256sum -c -; \
    tar -xJf "${tarball}" -C /usr/local --strip-components=1 --no-same-owner \
        --exclude='*/CHANGELOG.md' --exclude='*/LICENSE' --exclude='*/README.md'; \
    rm "${tarball}"

# The home folder comes world-writable; jobs may install into
# /usr/local/bin without sudo.
RUN chmod 755 /home/runner \
    && chown -R runner:runner /usr/local/bin

USER runner

RUN node --version && npm --version && gh --version && shellcheck --version \
    && make --version && g++ --version && python3 --version
