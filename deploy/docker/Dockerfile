# syntax=docker/dockerfile:1
# Junction docker 镜像：管理服务 + 默认版本的 mihomo、sing-box + s6-overlay（决策 D19、D43、D44）。
# 在仓库根目录构建：docker build -f deploy/docker/Dockerfile .
# 下载和编译都在构建平台上完成（交叉编译），运行阶段只有 COPY，多架构构建不需要 QEMU。

FROM --platform=$BUILDPLATFORM node:22-bookworm-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npx vite build

FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS build
ARG TARGETARCH
ARG TARGETVARIANT
ARG VERSION=dev
ARG S6_OVERLAY_VERSION=3.2.3.2
RUN apt-get update && apt-get install -y --no-install-recommends xz-utils && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist/ internal/webui/dist/
RUN set -eu; \
  case "$TARGETARCH/$TARGETVARIANT" in \
    amd64/*) arch=amd64 goarm= s6=x86_64 s6sum=e6befcc96a437a3831386ecfc51808c5d3e939dc5fe3c02ae9284599e8aa2408 ;; \
    arm64/*) arch=arm64 goarm= s6=aarch64 s6sum=b17f17a82e7a515c682a91edaf2ffdabb73f891981b6c1fd712115693a2f8b4c ;; \
    arm/v7) arch=armv7 goarm=7 s6=arm s6sum=9fc621c84370ab8fdf72dee51ba16c85a882d01bd2f3b388f8e1ee6bc03e00d3 ;; \
    *) echo "不支持的架构：$TARGETARCH/$TARGETVARIANT" >&2; exit 1 ;; \
  esac; \
  out=/out/rootfs; mkdir -p $out/usr/local/bin $out/usr/local/lib/junction; \
  CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH GOARM=$goarm \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o $out/usr/local/bin/junction ./cmd/junction; \
  cp deploy/common/kernel-run $out/usr/local/lib/junction/kernel-run; \
  scripts/fetch-kernels.sh $arch /tmp/kernels; \
  . deploy/kernels.lock; \
  install -D -m 755 /tmp/kernels/mihomo $out/opt/junction/kernels/mihomo/$MIHOMO_VERSION/mihomo; \
  install -D -m 755 /tmp/kernels/sing-box $out/opt/junction/kernels/sing-box/$SINGBOX_VERSION/sing-box; \
  base=https://github.com/just-containers/s6-overlay/releases/download/v$S6_OVERLAY_VERSION; \
  curl -fsSL --retry 3 -o /tmp/s6-noarch.tar.xz $base/s6-overlay-noarch.tar.xz; \
  curl -fsSL --retry 3 -o /tmp/s6-arch.tar.xz $base/s6-overlay-$s6.tar.xz; \
  echo "5379750ed30a84bbd2e2dd74847ba6b5bd29cd0b2e3ea2ec58049b57eb2eda12  /tmp/s6-noarch.tar.xz" | sha256sum -c -; \
  echo "$s6sum  /tmp/s6-arch.tar.xz" | sha256sum -c -; \
  tar -C $out -Jxpf /tmp/s6-noarch.tar.xz; \
  tar -C $out -Jxpf /tmp/s6-arch.tar.xz; \
  mkdir -p $out/etc/ssl/certs $out/usr/share; \
  cp /etc/ssl/certs/ca-certificates.crt $out/etc/ssl/certs/; \
  cp -R /usr/share/zoneinfo $out/usr/share/
COPY --chmod=755 deploy/docker/rootfs/ /out/rootfs/

FROM alpine:3.22
COPY --from=build /out/rootfs/ /
ENV PATH=/command:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    S6_KEEP_ENV=1 \
    S6_BEHAVIOUR_IF_STAGE2_FAILS=2 \
    S6_CMD_WAIT_FOR_SERVICES_MAXTIME=0 \
    DATA_DIR=/data \
    KERNELS_DIR=/data/kernels \
    MIHOMO_BIN=/data/kernels/mihomo/current/mihomo \
    SINGBOX_BIN=/data/kernels/sing-box/current/sing-box \
    KERNEL_API=http://127.0.0.1:9090 \
    CONTROLLER=s6 \
    S6_SERVICE_DIR=/run/service \
    UPDATE_REPORT_DIR=/run/junction/update \
    TUN_SUPPORTED=false
VOLUME /data
ENTRYPOINT ["/init"]
