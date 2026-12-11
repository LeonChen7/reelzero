FROM golang:1.26-alpine AS builder

# 默认用官方代理，并且核对依赖的校验和（不要关 GOSUMDB）；在国内构建时传 --build-arg GOPROXY=https://goproxy.cn,direct
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}
ENV GO111MODULE=on
ENV GOFLAGS="-buildvcs=false"

WORKDIR /app

RUN apk add --no-cache git

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o gateway ./app/gateway/api

# 固定版本（latest 每次构建可能不一样），用非 root 用户运行
FROM alpine:3.21

WORKDIR /app

RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -H -u 10001 app

COPY --from=builder /app/gateway ./gateway
COPY --from=builder /app/app/gateway/api/etc ./etc

# 日志只写标准输出，由容器运行时收集
ENV TIKTOK_LOG_STDOUT_ONLY=1
USER app

EXPOSE 8888

CMD ["./gateway", "-f", "etc/tiktok-api.yaml"]
