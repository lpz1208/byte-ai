#!/bin/bash

# 超级个体全栈交付系统 - 开发启动脚本

set -e

# 颜色定义
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

# 项目根目录
PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$PROJECT_ROOT"

# 检查依赖
check_dependencies() {
    echo -e "${YELLOW}检查依赖...${NC}"

    # 检查Go
    if ! command -v go &> /dev/null; then
        echo -e "${RED}错误: 未安装 Go${NC}"
        echo "请访问 https://golang.org/dl/ 下载安装"
        exit 1
    fi
    echo -e "${GREEN}✓ Go $(go version | awk '{print $3}')${NC}"

    # 检查Node.js
    if ! command -v node &> /dev/null; then
        echo -e "${RED}错误: 未安装 Node.js${NC}"
        echo "请访问 https://nodejs.org/ 下载安装"
        exit 1
    fi
    echo -e "${GREEN}✓ Node.js $(node -v)${NC}"

    # 检查npm
    if ! command -v npm &> /dev/null; then
        echo -e "${RED}错误: 未安装 npm${NC}"
        exit 1
    fi
    echo -e "${GREEN}✓ npm $(npm -v)${NC}"

    # 检查wails
    if ! command -v wails &> /dev/null; then
        echo -e "${RED}错误: 未安装 Wails CLI${NC}"
        echo "请运行: go install github.com/wailsapp/wails/v2/cmd/wails@latest"
        exit 1
    fi
    echo -e "${GREEN}✓ Wails CLI 已安装${NC}"

    echo -e "${GREEN}✓ 依赖检查通过${NC}"
}

# 安装后端依赖
install_backend() {
    echo -e "${YELLOW}安装后端依赖...${NC}"

    cd "$PROJECT_ROOT/backend"

    if [ ! -f "go.sum" ]; then
        go mod tidy
    fi

    echo -e "${GREEN}✓ 后端依赖就绪${NC}"
}

# 安装桌面应用前端依赖
install_desktop() {
    echo -e "${YELLOW}安装桌面应用前端依赖...${NC}"

    cd "$PROJECT_ROOT/desktop-app/frontend"

    if [ ! -d "node_modules" ]; then
        npm install
    fi

    echo -e "${GREEN}✓ 桌面应用前端依赖就绪${NC}"
}

# 启动后端服务
start_backend() {
    echo -e "${YELLOW}启动后端服务...${NC}"

    cd "$PROJECT_ROOT/backend"

    # 创建logs目录
    mkdir -p logs

    # 启动后端（后台运行）
    nohup go run cmd/server/main.go > logs/backend.log 2>&1 &
    BACKEND_PID=$!
    echo $BACKEND_PID > logs/backend.pid

    echo -e "${GREEN}✓ 后端服务已启动 (PID: $BACKEND_PID)${NC}"
    echo "日志文件: backend/logs/backend.log"

    # 等待后端启动
    echo "等待后端服务启动..."
    sleep 5

    if kill -0 $BACKEND_PID 2>/dev/null; then
        echo -e "${GREEN}✓ 后端服务运行中${NC}"
    else
        echo -e "${RED}✗ 后端服务启动失败${NC}"
        echo "查看日志: tail -f backend/logs/backend.log"
        exit 1
    fi
}

# 启动桌面应用
start_desktop() {
    echo -e "${YELLOW}启动桌面应用...${NC}"

    cd "$PROJECT_ROOT/desktop-app"

    echo -e "${GREEN}✓ 正在启动 Wails 开发模式...${NC}"
    echo "桌面应用将自动打开窗口"

    # 前台运行 wails dev（Ctrl+C 停止）
    wails dev
}

# 打印访问信息
print_info() {
    echo ""
    echo -e "${GREEN}========================================${NC}"
    echo -e "${GREEN}  超级个体全栈交付系统已启动！${NC}"
    echo -e "${GREEN}========================================${NC}"
    echo ""
    echo "后端地址: ${GREEN}http://localhost:8083${NC}"
    echo "桌面应用: ${GREEN}Wails 窗口自动打开${NC}"
    echo ""
    echo "查看日志:"
    echo "  后端: tail -f backend/logs/backend.log"
    echo ""
    echo "停止服务:"
    echo "  Ctrl+C 停止桌面应用"
    echo "  ./scripts/stop.sh 停止后端"
    echo ""
    echo -e "${GREEN}========================================${NC}"
}

# 主函数
main() {
    echo -e "${GREEN}"
    echo "  ______          _        ___  ____ "
    echo " |  ____|        | |      |__ \\|___ |"
    echo " | |__ _ __ __ _| | __      | |  |_ ||"
    echo " |  __| '__/ _\` | |/ /      | |   | | |"
    echo " | |  | | | (_| |   <  /\\__/ /  _| || |"
    echo " |_|  |_|  \\__,_|_|\\_\\ \\____/  (_)___|"
    echo ""
    echo -e "${NC}超级个体全栈交付系统 - 开发环境启动"
    echo ""

    check_dependencies
    install_backend
    install_desktop
    start_backend
    print_info
    start_desktop
}

main
