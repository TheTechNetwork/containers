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

# actions/setup-node looks for Node in the tool cache, not on the PATH, and
# downloads it when it is not there. The runner's own tool cache is in its work
# folder, which is empty in every new pod, so point it here.
ENV RUNNER_TOOL_CACHE=/opt/hostedtoolcache

# Node goes into the tool cache and, as hard links to the same files, on the PATH.
RUN set -eux; \
    cd /tmp; \
    tarball="node-v${NODE_VERSION}-linux-x64.tar.xz"; \
    curl -fsSLO "https://nodejs.org/dist/v${NODE_VERSION}/${tarball}"; \
    curl -fsSL "https://nodejs.org/dist/v${NODE_VERSION}/SHASUMS256.txt" | grep " ${tarball}\$" | sha256sum -c -; \
    cache="${RUNNER_TOOL_CACHE}/node/${NODE_VERSION}"; \
    mkdir -p "${cache}/x64"; \
    tar -xJf "${tarball}" -C "${cache}/x64" --strip-components=1 --no-same-owner \
        --exclude='*/CHANGELOG.md' --exclude='*/LICENSE' --exclude='*/README.md'; \
    touch "${cache}/x64.complete"; \
    chown -R runner:runner "${RUNNER_TOOL_CACHE}"; \
    cp -al "${cache}/x64/." /usr/local/; \
    rm "${tarball}"

# Chrome at /usr/bin/google-chrome with the libraries it needs, as on GitHub's
# hosted Ubuntu runners, so that browser tests install nothing.
RUN set -eux; \
    cd /tmp; \
    curl -fsSLO https://dl.google.com/linux/direct/google-chrome-stable_current_amd64.deb; \
    apt-get -qq update; \
    apt-get -qq install -y --no-install-recommends \
        ./google-chrome-stable_current_amd64.deb fonts-noto-color-emoji; \
    rm -rf google-chrome-stable_current_amd64.deb /var/lib/apt/lists/*

# The home folder comes world-writable; jobs may install into
# /usr/local/bin without sudo. Node is the runner's already; chown on it again
# would store a second copy of it.
RUN chmod 755 /home/runner \
    && find /usr/local/bin ! -user runner -exec chown -h runner:runner {} +

USER runner

RUN node --version && npm --version && gh --version && shellcheck --version \
    && make --version && g++ --version && python3 --version && google-chrome --version
