FROM debian:stable-slim

RUN apt-get update && apt-get install -y \
    ca-certificates \
    build-essential \
    pkg-config \
    xz-utils \
    ripgrep \
    patch \
    unzip \
    file \
    curl \
    git \
    jq \
    && rm -rf /var/lib/apt/lists/*

RUN curl -fsSL https://antigravity.google/cli/install.sh | bash
ENV PATH="/root/.local/bin:$PATH"
WORKDIR /workspace

ENTRYPOINT ["agy"]
