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
RUN CGO_ENABLED=0 GOOS=linux go build -o main ./cmd/server

FROM mcr.microsoft.com/dotnet/sdk:8.0-alpine AS openxml-builder
ARG OPENXML_RUNTIME_ID=linux-musl-x64
WORKDIR /src
COPY tools/openxml-validator/ ./
RUN dotnet publish -c Release -r ${OPENXML_RUNTIME_ID} --self-contained true \
    -p:PublishSingleFile=true -p:DebugType=None -p:DebugSymbols=false -o /out

# 使用轻量级的 Alpine 镜像作为运行环境
FROM alpine:latest

ARG ENABLE_LOCAL_RENDER=true

RUN apk add --no-cache ca-certificates icu-libs libgcc libstdc++

COPY deploy/fonts/local.conf /etc/fonts/local.conf

RUN if [ "$ENABLE_LOCAL_RENDER" = "true" ]; then \
        apk add --no-cache libreoffice-writer fontconfig font-noto-cjk ttf-liberation python3 py3-pypdf && \
        fc-cache -f; \
    fi

# 设置工作目录
WORKDIR /app

# 复制构建好的可执行文件
COPY --from=builder /app/main .
COPY --from=openxml-builder /out/OpenXmlValidator /app/openxml-validator

ENV OPENXML_VALIDATOR_BIN=/app/openxml-validator \
    OPENXML_VALIDATOR_REQUIRED=true \
    LANG=C.UTF-8 \
    LC_ALL=C.UTF-8 \
    HOME=/tmp

# 复制必要的配置文件或静态资源（如果有）
# 配置必须通过运行时环境变量或只读挂载注入，禁止将 .env 打入镜像
# COPY --from=builder /app/config.yaml . 

# 暴露端口
EXPOSE 8080

# 运行应用程序
CMD ["./main"]
