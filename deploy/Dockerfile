# 使用官方 Golang 镜像作为构建环境
FROM golang:1.24-alpine AS builder

# 设置工作目录
WORKDIR /app

# 设置 Go 代理以加速下载
ENV GOPROXY=https://goproxy.cn,direct

# 复制 go.mod 和 go.sum 文件
COPY go.mod go.sum ./

# 下载依赖
RUN go mod download

# 复制源代码
COPY . .

# 构建应用程序
# CGO_ENABLED=0 表示禁用 CGO，构建静态链接的可执行文件
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o paper-service ./cmd/server

FROM mcr.microsoft.com/dotnet/sdk:8.0-alpine AS openxml-builder
ARG OPENXML_RUNTIME_ID=linux-musl-x64
WORKDIR /src
COPY tools/openxml-validator/ ./
RUN dotnet publish -c Release -r ${OPENXML_RUNTIME_ID} --self-contained true \
    -p:PublishSingleFile=true -p:DebugType=None -p:DebugSymbols=false -o /out

# 使用轻量级的 Alpine 镜像作为运行环境
FROM alpine:latest

ARG ENABLE_LOCAL_RENDER=true

# 安装 curl 用于健康检查
RUN apk add --no-cache ca-certificates curl icu-libs libgcc libstdc++

COPY deploy/fonts/local.conf /etc/fonts/local.conf

# 可选：部署常驻 unoserver（参考 Stirling-PDF 架构），优先走 unoconvert 减少冷启动耗时
RUN if [ "$ENABLE_LOCAL_RENDER" = "true" ]; then \
        apk add --no-cache libreoffice-writer fontconfig font-noto-cjk ttf-liberation python3 py3-pypdf && \
        fc-cache -f; \
    fi

# 设置工作目录
WORKDIR /app

# 复制构建好的可执行文件
COPY --from=builder /app/paper-service .
COPY --from=openxml-builder /out/OpenXmlValidator /app/openxml-validator

ENV OPENXML_VALIDATOR_BIN=/app/openxml-validator \
    OPENXML_VALIDATOR_REQUIRED=true \
    LANG=C.UTF-8 \
    LC_ALL=C.UTF-8 \
    HOME=/tmp

# 配置必须通过运行时环境变量或只读挂载注入，禁止将 .env 打入镜像

# 创建必要的目录
RUN mkdir -p /app/uploads /app/logs

# 暴露端口
EXPOSE 8002

# 运行应用程序
CMD ["./paper-service"]
