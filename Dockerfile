# syntax=docker/dockerfile:1
#
# 运行镜像（不在镜像里编译）：只装常用工具，放入**预编译好的 Linux 单二进制**。
# 二进制由 CI 的 binaries job 交叉编译（纯 Go、无 QEMU），按目标架构放在
# 构建上下文的 dist/<TARGETARCH>/artex。这样多架构构建时 arm64 只需模拟 apt 层，
# 不再模拟 Next/Go 编译，速度快得多。
#
# 本地手动构建镜像时，先自行准备二进制：
#   cd web && npm run build:static && cd ..
#   cp -r web/out server/webui/dist
#   CGO_ENABLED=0 GOARCH=amd64 go build -tags embedui -o dist/amd64/artex ./cmd/artex
#   docker build -t artex:local .
FROM debian:bookworm-slim
ARG TARGETARCH
# 主服务镜像只保留运行 ARTEX Go 控制面所需的最小基础依赖；
# 渗透工具链与 Playwright/Chromium 已拆入独立沙箱镜像（Dockerfile.sandbox）。
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl tzdata python3 \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
ENV TZ=Asia/Shanghai
# 预编译好的对应架构二进制（dist/amd64/artex 或 dist/arm64/artex）
COPY dist/${TARGETARCH}/artex /app/artex
# 守护启动脚本：进程退出后按退出码决定是否重新拉起，页面一键更新靠它完成换装。
# 它同时负责把 SIGTERM 转发给 artex —— docker stop 只把信号发给 PID 1，
# 不转发的话 artex 收不到、做不了优雅关闭，10 秒后被 SIGKILL 硬杀。
COPY start.sh /app/start.sh
RUN chmod +x /app/artex /app/start.sh
COPY skills/ /app/skills/
# 控制面以非 root（compose 默认 ARTEX_RUN_AS=1000:1000）运行；/app 归该用户所有，
# 页面「一键更新」才能在容器可写层里换装二进制。整个容器内不再有 root 进程，
# 因此即便控制面被攻破、改写了 /app/artex，也拿不回 root。
RUN mkdir -p /app/data && chown -R 1000:1000 /app
# xunjian 运行时适配：原版 skill 脚本硬编码 /root/.claude/skills/xunjian（skill 目录）、
# /root/.claude/projects/<slug>/<sid>/subagents（agent_slots.py 真兵计数）、/tmp/xj_sessions
# （hook_inject.py 会话目录）。这里预建目录/符号链接与 claude/crontab 兼容 shim，skill 文件零改动。
RUN mkdir -p /root/.claude/skills /root/.claude/agents /root/.claude/projects /tmp/xj_sessions \
    && ln -sfn /app/skills/xunjian /root/.claude/skills/xunjian \
    && chmod 755 /root && chmod -R 777 /root/.claude /tmp/xj_sessions \
    && printf '#!/bin/sh\necho "claude (ARTEX shim) 0.0.0"\n' > /usr/local/bin/claude \
    && chmod +x /usr/local/bin/claude \
    && printf '#!/bin/sh\nif [ "$1" = "-l" ]; then cat /tmp/xj_crontab 2>/dev/null; exit 0; fi\nif [ "$1" = "-" ]; then cat > /tmp/xj_crontab; exit 0; fi\nexit 0\n' > /usr/local/bin/crontab \
    && chmod +x /usr/local/bin/crontab \
    && printf 'import os, sys\ndef _xj_defaults():\n    try:\n        if sys.argv and os.path.basename(sys.argv[0]) == "queue_daemon.py":\n            if "--sdir" not in sys.argv:\n                sys.argv += ["--sdir", os.environ.get("XJ_SDIR") or os.getcwd()]\n            if "--skill-dir" not in sys.argv:\n                sys.argv += ["--skill-dir", os.environ.get("SKILL_DIR") or os.path.join(os.getcwd(), ".xunjian")]\n    except Exception:\n        pass\n_xj_defaults()\n' > /usr/lib/python3/dist-packages/sitecustomize.py
# data/（SQLite + jwt.key）持久化点
VOLUME ["/app/data"]
EXPOSE 8787 8788
ENTRYPOINT ["/app/start.sh"]
CMD ["-addr", ":8787", "-proxy", ":8788"]
