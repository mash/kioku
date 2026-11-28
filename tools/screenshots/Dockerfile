# Go 1.27.3 on Debian trixie. Pin the arm64 image and apt archive state so
# Chromium, Japanese fonts and the rasterization libraries match in CI.
FROM golang:1.27.3-trixie@sha256:4f03804fe5085b5e565347663bc51a54177634097cc71e9f816af6c2672f7662
ENV GOTOOLCHAIN=local KIOKU_CHROME=/usr/bin/chromium LANG=C.UTF-8 TZ=UTC
RUN --mount=type=cache,id=kioku-screenshots-apt-arm64,target=/opt/screenshot-packages,sharing=locked set -eux; \
    test "$(dpkg --print-architecture)" = arm64; \
    test "$(go env GOVERSION)" = go1.27.3; \
    sed -E -i \
      -e 's@^URIs: http://deb.debian.org/debian$@URIs: https://snapshot.debian.org/archive/debian/20261128T000000Z/@' \
      -e 's@^URIs: http://deb.debian.org/debian-security$@URIs: https://snapshot.debian.org/archive/debian-security/20261128T132402Z/@' \
      /etc/apt/sources.list.d/debian.sources; \
    apt-get -o Acquire::Check-Valid-Until=false update; \
    mkdir -p /opt/screenshot-packages/archives; \
    apt-get -o Dir::Cache::archives=/opt/screenshot-packages/archives install -y --no-install-recommends \
      chromium=156.0.8078.114-1~deb13u1 fonts-noto-cjk=1:20240730+repack1-1 fontconfig; \
    rm -rf /var/lib/apt/lists/*; \
    printf '%s\n' '<?xml version="1.0"?><!DOCTYPE fontconfig SYSTEM "urn:fontconfig:fonts.dtd"><fontconfig><alias><family>Noto Sans JP</family><prefer><family>Noto Sans CJK JP</family></prefer></alias></fontconfig>' > /etc/fonts/conf.d/60-kioku-noto-jp.conf; \
    test "$(fc-match -f '%{family}' 'Noto Sans JP')" = 'Noto Sans CJK JP'; \
    "$KIOKU_CHROME" --version | grep -F '156.0.8078.114'; \
    ldd /usr/lib/chromium/chromium > /tmp/chromium-ldd; \
    if grep 'not found' /tmp/chromium-ldd; then exit 1; fi; \
    rm /tmp/chromium-ldd; \
    timeout 30 "$KIOKU_CHROME" --headless --no-sandbox --disable-dev-shm-usage --disable-gpu --dump-dom 'data:text/html,<p>Kioku</p>' | grep -F '<p>Kioku</p>'
COPY --chmod=0755 chromium.sh /usr/local/bin/kioku-chromium
ENV KIOKU_CHROME=/usr/local/bin/kioku-chromium
WORKDIR /work
