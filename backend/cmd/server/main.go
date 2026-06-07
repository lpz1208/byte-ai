package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/super-individual/backend/internal/config"
	"github.com/super-individual/backend/internal/orchestrator"
	"github.com/super-individual/backend/internal/server"
)

func init() {
	// Fix Windows console garbled text: set code page to UTF-8 (65001).
	// Go outputs UTF-8, but Windows defaults to GBK (936), causing mojibake.
	if runtime.GOOS == "windows" {
		_ = exec.Command("cmd", "/c", "chcp", "65001").Run()
	}
}

func main() {
	cfgPath := "config.yaml"
	if len(os.Args) > 1 {
		cfgPath = os.Args[1]
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Printf("[Main] config load error, falling back to defaults: %v", err)
		cfg = config.Default()
	}

	// 支持多种 LLM Provider（优先级：环境变量 > 配置文件）
	// 优先级: GLM > DeepSeek > Doubao > OpenAI
	if v := os.Getenv("GLM_API_KEY"); v != "" {
		// GLM (智谱AI) — Anthropic 兼容
		cfg.Model.APIKey = v
		cfg.Model.BaseURL = "https://open.bigmodel.cn/api/anthropic"
		if model := os.Getenv("GLM_MODEL"); model != "" {
			cfg.Model.Model = model
		} else {
			cfg.Model.Model = "glm-4"
		}
		log.Printf("[Main] Using GLM: model=%s", cfg.Model.Model)
	} else if v := os.Getenv("DEEPSEEK_API_KEY"); v != "" {
		// DeepSeek — OpenAI 兼容
		cfg.Model.APIKey = v
		cfg.Model.BaseURL = "https://api.deepseek.com/v1"
		if model := os.Getenv("DEEPSEEK_MODEL"); model != "" {
			cfg.Model.Model = model
		} else {
			cfg.Model.Model = "deepseek-chat"
		}
		log.Printf("[Main] Using DeepSeek: model=%s", cfg.Model.Model)
	} else if v := os.Getenv("DOUBAO_API_KEY"); v != "" {
		// 豆包（Volces/火山引擎）— OpenAI 兼容
		cfg.Model.APIKey = v
		if v := os.Getenv("DOUBAO_MODEL"); v != "" {
			cfg.Model.Model = v
		}
		log.Printf("[Main] Using Doubao: model=%s", cfg.Model.Model)
	} else if v := os.Getenv("OPENAI_API_KEY"); v != "" {
		// OpenAI
		cfg.Model.APIKey = v
		cfg.Model.BaseURL = "https://api.openai.com/v1"
		if model := os.Getenv("OPENAI_MODEL"); model != "" {
			cfg.Model.Model = model
		} else {
			cfg.Model.Model = "gpt-4"
		}
		log.Printf("[Main] Using OpenAI: model=%s", cfg.Model.Model)
	}

	log.Println("[Main] config loaded")

	// 打印 LLM 配置信息（隐藏 API Key 的主要部分）
	if cfg.Model.APIKey != "" {
		maskedKey := maskAPIKey(cfg.Model.APIKey)
		// 检测 provider 类型
		provider := "unknown"
		if strings.Contains(cfg.Model.BaseURL, "bigmodel") {
			provider = "GLM (Anthropic)"
		} else if strings.Contains(cfg.Model.BaseURL, "deepseek") {
			provider = "DeepSeek (OpenAI)"
		} else if strings.Contains(cfg.Model.BaseURL, "volces") {
			provider = "Doubao (OpenAI)"
		} else if strings.Contains(cfg.Model.BaseURL, "openai") {
			provider = "OpenAI"
		}
		log.Printf("[Main] LLM: provider=%s, model=%s, api_key=%s",
			provider, cfg.Model.Model, maskedKey)
	} else {
		log.Printf("[Main] LLM: WARNING - API Key not set!")
	}

	orch, _, wsMgr, metricsStore, err := orchestrator.NewOrchestratorFromConfig(cfg)
	if err != nil {
		log.Fatalf("[Main] failed to create orchestrator: %v", err)
	}
	log.Println("[Main] orchestrator created")

	hub := server.NewHub()

	orch.OnEvent = func(event orchestrator.PipelineEvent) {
		hub.Send(event)
	}

	go hub.Run()
	log.Println("[Main] WebSocket hub started")

	router := server.NewRouter(orch, hub, wsMgr, metricsStore)

	serverErr := make(chan error, 1)
	go func() {
		serverErr <- router.Serve(cfg.Server.Addr)
	}()

	log.Printf("[Main] server starting on %s", cfg.Server.Addr)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		if err != nil {
			log.Fatalf("[Main] server error: %v", err)
		}
	case sig := <-quit:
		log.Printf("[Main] received signal %s, shutting down...", sig)
		_, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}

	log.Println("[Main] server stopped")
	fmt.Println("Goodbye!")
}

// maskAPIKey safely masks an API key for logging, showing only the last 8 chars.
func maskAPIKey(key string) string {
	if len(key) <= 8 {
		return "***<too short>"
	}
	return "***" + key[len(key)-8:]
}
