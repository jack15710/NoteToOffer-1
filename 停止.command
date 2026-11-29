#!/bin/bash
cd "$(dirname "$0")"
./onekey/stop.sh
read -n 1 -s -r -p "按任意键关闭此窗口…"
