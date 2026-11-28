#!/usr/bin/env bash
# 编译前端 + 后端并启动服务，用于本地预览。
#
# 用法:
#   scripts/start.sh               构建全部，然后启动
#   scripts/start.sh --no-build    跳过构建，直接启动现有 bin/todo
#   scripts/start.sh --port 9000   监听 127.0.0.1:9000（默认 8787）
#
# 其余配置通过环境变量传入，例如 TODO_DATA_DIR、TODO_TOKEN、TODO_LOG_LEVEL，
# 完整列表见 .env.example。
set -euo pipefail

cd "$(dirname "$0")/.."

usage() {
  cat <<'EOF'
用法: scripts/start.sh [--no-build] [--port N] [-h]

  --no-build   跳过 npm/go 构建，直接启动已有的 bin/todo
  --port N     监听 127.0.0.1:N（覆盖 TODO_LISTEN，默认 127.0.0.1:8787）
  -h, --help   显示本帮助
EOF
}

build=1
while [ $# -gt 0 ]; do
  case "$1" in
    --no-build | --skip-build) build=0 ;;
    --port)
      [ $# -ge 2 ] || { echo "start.sh: --port 需要一个端口号" >&2; exit 2; }
      export TODO_LISTEN="127.0.0.1:$2"
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      echo "start.sh: 未知参数 $1" >&2
      usage >&2
      exit 2
      ;;
  esac
  shift
done

if [ "$build" = 1 ]; then
  command -v npm >/dev/null 2>&1 || {
    echo "start.sh: 需要 npm（Node.js 24+ 与 Go 1.27+）" >&2
    exit 1
  }
  command -v go >/dev/null 2>&1 || {
    echo "start.sh: 需要 go（Go 1.27+）" >&2
    exit 1
  }

  if [ ! -d web/node_modules ]; then
    echo "==> 安装前端依赖"
    (cd web && npm ci)
  fi

  echo "==> 构建前端（web/dist）"
  (cd web && npm run build)

  echo "==> 构建后端（bin/todo）"
  version="${TODO_VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
  go build -trimpath \
    -ldflags "-s -w -X github.com/cn-maul/todo/internal/buildinfo.Version=${version}" \
    -o bin/todo ./cmd/todo
fi

if [ ! -x bin/todo ]; then
  echo "start.sh: bin/todo 不存在，去掉 --no-build 先构建一次" >&2
  exit 1
fi

listen="${TODO_LISTEN:-127.0.0.1:8787}"
data_dir="${TODO_DATA_DIR:-./data}"
browse="$listen"
case "$listen" in
  0.0.0.0:*) browse="127.0.0.1:${listen#*:}" ;;
  \[::\]:*) browse="127.0.0.1:${listen##*]:}" ;;
esac

echo
echo "==> 服务地址: http://$browse"
echo "    数据目录: $data_dir"
if [ -n "${TODO_TOKEN:-}" ]; then
  echo "    登录 Token: 已由 TODO_TOKEN 提供"
elif [ -f "$data_dir/token" ]; then
  echo "    登录 Token: $data_dir/token（运行 ./bin/todo token 可查看）"
else
  echo "    登录 Token: 首次启动会生成到 $data_dir/token（运行 ./bin/todo token 查看）"
fi
echo "    停止服务: Ctrl+C"
echo

exec ./bin/todo serve
