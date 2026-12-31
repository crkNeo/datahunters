#!/usr/bin/env bash
#
# run.sh — 建置並啟動儀表板 server。
#
#   ./run.sh
#
# 需要提權時(server 綁 80/443)整支腳本一起 sudo:
#
#   sudo ./run.sh
#
# 註:原本的資料採集器 collector 已隨「爆發型態」一併移除,現在只剩 server。
#
set -uo pipefail
cd "$(dirname "$0")"

if [[ ! -f .env ]]; then
  echo "run.sh: 找不到 backend/.env — server 會從這裡讀 MYSQL_DSN" >&2
fi

# 先建置再執行,而不是用 go run:go run 會另外生一層行程,Ctrl-C 之後常留下孤兒。
mkdir -p bin
echo "run.sh: building…"
go build -o bin/server ./cmd/server || exit 1

srv_pid=""
cleanup() {
  trap - INT TERM EXIT
  [[ -n "$srv_pid" ]] && kill "$srv_pid" 2>/dev/null
  for _ in 1 2 3; do
    { [[ -n "$srv_pid" ]] && kill -0 "$srv_pid" 2>/dev/null; } || break
    sleep 1
  done
  [[ -n "$srv_pid" ]] && kill -9 "$srv_pid" 2>/dev/null
  wait 2>/dev/null
}
trap 'cleanup; exit 130' INT TERM
trap cleanup EXIT

# server 意外結束(當掉、被系統砍掉)就自動重開;Ctrl-C 會照常停掉、不重開。
# 開起來不到 30 秒就結束算「開不起來」(設定錯、埠被占用),連續 5 次就放棄。
fails=0
while true; do
  started=$SECONDS
  # 用行程替換而非管線,這樣 $! 拿到的是程式本身的 PID 而不是 sed 的。
  ./bin/server > >(sed -u 's/^/[server] /') 2>&1 &
  srv_pid=$!
  echo "run.sh: server pid=$srv_pid"

  wait "$srv_pid"
  code=$?
  srv_pid=""
  ran=$((SECONDS - started))
  why=""
  [[ $code -eq 137 ]] && why="(被強制砍掉,多半是記憶體不夠;用 dmesg -T | grep -i oom 確認)"
  echo "run.sh: $(date '+%F %T') server 結束了,代碼 $code,跑了 ${ran} 秒 $why" >&2
  if (( ran < 30 )); then fails=$((fails + 1)); else fails=0; fi
  if (( fails >= 5 )); then
    echo "run.sh: 連續 5 次開不起來,放棄。先看上面的錯誤訊息。" >&2
    exit 1
  fi
  echo "run.sh: 5 秒後自動重開…" >&2
  sleep 5
done
