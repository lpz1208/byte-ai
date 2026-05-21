#!/bin/bash

# 停止所有服务

set -e

PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$PROJECT_ROOT"

echo "停止服务..."

# 停止后端
if [ -f "backend/logs/backend.pid" ]; then
    BACKEND_PID=$(cat backend/logs/backend.pid)
    if kill -0 $BACKEND_PID 2>/dev/null; then
        echo "停止后端服务 (PID: $BACKEND_PID)..."
        kill $BACKEND_PID
        rm backend/logs/backend.pid
        echo "✓ 后端服务已停止"
    else
        echo "后端服务未运行"
        rm -f backend/logs/backend.pid
    fi
fi

# 停止前端
if [ -f "backend/logs/frontend.pid" ]; then
    FRONTEND_PID=$(cat backend/logs/frontend.pid)
    if kill -0 $FRONTEND_PID 2>/dev/null; then
        echo "停止前端服务 (PID: $FRONTEND_PID)..."
        kill $FRONTEND_PID
        rm backend/logs/frontend.pid
        echo "✓ 前端服务已停止"
    else
        echo "前端服务未运行"
        rm -f backend/logs/frontend.pid
    fi
fi

echo "所有服务已停止"
