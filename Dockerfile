# Build the manager binary
# ===== 全局 ARG 定义（必须放在所有 FROM 之前）=====
ARG BASE_GO_IMAGE=golang:1.24
ARG BASE_DISTROLESS_IMAGE=distroless:nonroot
# ==================================================

FROM ${BASE_GO_IMAGE} AS builder

ARG TARGETOS
ARG TARGETARCH

WORKDIR /workspace
# Copy the Go Modules manifests
COPY go.mod go.mod
COPY go.sum go.sum

# 设置 Go Proxy（✅新增这一行）
#ENV GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=https://goproxy.io,direct

# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN go mod download

# Copy the go source
COPY cmd/main.go cmd/main.go
COPY api/ api/
COPY internal/controller/ internal/controller/

# Build
# the GOARCH has not a default value to allow the binary be built according to the host where the command
# was called. For example, if we call make docker-build in a local env which has the Apple Silicon M1 SO
# the docker BUILDPLATFORM arg will be linux/arm64 when for Apple x86 it will be linux/amd64. Therefore,
# by leaving it empty we can ensure that the container and binary shipped on it will have the same platform.
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -a -o manager cmd/main.go

# Use distroless as minimal base image to package the manager binary
# Refer to https://github.com/GoogleContainerTools/distroless for more details

FROM ${BASE_DISTROLESS_IMAGE}
#FROM alpine:3.20
WORKDIR /
COPY --from=builder /workspace/manager .
USER 65532:65532

ENTRYPOINT ["/manager"]
