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

# 检查环境变量
check_env() {
    echo -e "${YELLOW}检查环境变量...${NC}"

    if [ -z "$DOUBAO_API_KEY" ]; then
        echo -e "${RED}错误: DOUBAO_API_KEY 环境变量未设置${NC}"
        echo "请设置: export DOUBAO_API_KEY=\"YOUR_API_KEY_HERE\""
        exit 1
    fi

    if [ -z "$DOUBAO_MODEL" ]; then
        echo -e "${YELLOW}警告: DOUBAO_MODEL 未设置，使用默认值${NC}"
        export DOUBAO_MODEL="YOUR_MODEL_HERE"
    fi

    echo -e "${GREEN}✓ 环境变量检查通过${NC}"
}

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

    echo -e "${GREEN}✓ 依赖检查通过${NC}"
}

# 初始化Conduit仓库
init_conduit() {
    echo -e "${YELLOW}初始化 Conduit 仓库...${NC}"

    CONDUIT_DIR="$PROJECT_ROOT/workspace/conduit"

    if [ ! -d "$CONDUIT_DIR" ]; then
        echo "克隆 Conduit 仓库..."
        mkdir -p "$(dirname "$CONDUIT_DIR")"
        git clone https://github.com/TonyMckes/conduit-realworld-example-app.git "$CONDUIT_DIR"
    fi

    cd "$CONDUIT_DIR"

    if [ ! -d "node_modules" ]; then
        echo "安装 Conduit 依赖..."
        npm install
    fi

    echo -e "${GREEN}✓ Conduit 仓库就绪${NC}"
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

# 安装前端依赖
install_frontend() {
    echo -e "${YELLOW}安装前端依赖...${NC}"

    cd "$PROJECT_ROOT/frontend"

    if [ ! -d "node_modules" ]; then
        npm install
    fi

    echo -e "${GREEN}✓ 前端依赖就绪${NC}"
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

# 启动前端服务
start_frontend() {
    echo -e "${YELLOW}启动前端服务...${NC}"

    cd "$PROJECT_ROOT/frontend"

    # 启动前端（后台运行）
    nohup npm run dev > ../backend/logs/frontend.log 2>&1 &
    FRONTEND_PID=$!
    echo $FRONTEND_PID > ../backend/logs/frontend.pid

    echo -e "${GREEN}✓ 前端服务已启动 (PID: $FRONTEND_PID)${NC}"
    echo "日志文件: backend/logs/frontend.log"

    # 等待前端启动
    echo "等待前端服务启动..."
    sleep 5

    if kill -0 $FRONTEND_PID 2>/dev/null; then
        echo -e "${GREEN}✓ 前端服务运行中${NC}"
    else
        echo -e "${RED}✗ 前端服务启动失败${NC}"
        echo "查看日志: tail -f backend/logs/frontend.log"
        exit 1
    fi
}

# 打印访问信息
print_info() {
    echo ""
    echo -e "${GREEN}========================================${NC}"
    echo -e "${GREEN}  超级个体全栈交付系统已启动！${NC}"
    echo -e "${GREEN}========================================${NC}"
    echo ""
    echo "前端地址: ${GREEN}http://localhost:5173${NC}"
    echo "后端地址: ${GREEN}http://localhost:8080${NC}"
    echo "API文档:  ${GREEN}http://localhost:8080/healthz${NC}"
    echo ""
    echo "查看日志:"
    echo "  后端: tail -f backend/logs/backend.log"
    echo "  前端: tail -f backend/logs/frontend.log"
    echo ""
    echo "停止服务:"
    echo "  ./scripts/stop.sh"
    echo ""
    echo -e "${GREEN}========================================${NC}"
}

# 主函数
main() {
    echo -e "${GREEN}"
    echo "  ______          _        ___  ____ "
    echo " |  ____|        | |      |__ \|___ |"
    echo " | |__ _ __ __ _| | __      | |  |_ ||"
    echo " |  __| '__/ _\` | |/ /      | |   | | |"
    echo " | |  | | | (_| |   <  /\__/ /  _| || |"
    echo " |_|  |_|  \__,_|_|\_\ \____/  (_)___|"
    echo ""
    echo -e "${NC}超级个体全栈交付系统 - 开发环境启动"
    echo ""

    check_env
    check_dependencies
    init_conduit
    install_backend
    install_frontend
    start_backend
    start_frontend
    print_info
}

main
