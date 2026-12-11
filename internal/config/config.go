package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	Port          string
	CheckCron     string
	ServerChanKey string
	VodBaseURL    string
	VodDetailURL  string
	DBPath        string
	LogFile       string
}

// Load 从 .env 文件与环境变量加载配置。
//
// flag 解析由调用方（main）完成，路径通过 envPath 传入，避免 flag.Parse
// 与 testing 包冲突，同时使 Load 可被单元测试。
//
// 配置优先级：默认值 < .env 文件 < 环境变量（环境变量优先级最高）。
func Load(envPath string) (*Config, error) {
	// 1. 默认值（VodBaseURL 的默认值在末尾统一兜底）
	cfg := &Config{
		Port:      "8080",
		CheckCron: "0 * * * *",
		DBPath:    "anime-tip.db",
		LogFile:   "logs/anime-tip.log",
	}

	// 2. 从 .env 文件读取。
	// godotenv.Load 只写入进程中尚不存在的键（含值为空的键），
	// 因此进程环境变量天然优先于 .env。
	path := resolveEnvPath(envPath)
	err := godotenv.Load(path)
	switch {
	case err == nil:
		// 文件存在且解析成功
	case errors.Is(err, os.ErrNotExist):
		// 默认 .env 不存在属正常情况，静默跳过；
		// 若是显式指定的路径不存在，给出提示但不致命
		if envPath != "" || os.Getenv("ENV_FILE") != "" {
			fmt.Fprintf(os.Stderr, "提示: 配置文件 %s 不存在，使用默认值与环境变量\n", path)
		}
	default:
		// 解析失败视为致命错误，避免半截配置进入系统
		return nil, fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
	}

	// 3. 环境变量覆盖（优先级最高）。空值的环境变量不覆盖 .env 与默认值。
	overrideFromEnv(cfg)

	// 4. 数据源地址仍未显式设置（空）时，回退到内置默认数据源。
	if cfg.VodBaseURL == "" {
		cfg.VodBaseURL = "https://cj.lziapi.com"
	}

	return cfg, nil
}

// resolveEnvPath 解析 .env 路径：显式传入 > ENV_FILE 环境变量 > 默认 .env。
func resolveEnvPath(envPath string) string {
	if envPath != "" {
		return envPath
	}
	if v := os.Getenv("ENV_FILE"); v != "" {
		return v
	}
	return ".env"
}

// overrideFromEnv 用环境变量覆盖配置项，只有非空的环境变量才会覆盖。
func overrideFromEnv(cfg *Config) {
	if v := os.Getenv("PORT"); v != "" {
		cfg.Port = v
	}
	if v := os.Getenv("CHECK_CRON"); v != "" {
		cfg.CheckCron = v
	}
	if v := os.Getenv("SERVER_CHAN_KEY"); v != "" {
		cfg.ServerChanKey = v
	}
	if v := os.Getenv("VOD_BASE_URL"); v != "" {
		cfg.VodBaseURL = v
	}
	if v := os.Getenv("VOD_DETAIL_URL"); v != "" {
		cfg.VodDetailURL = v
	}
	if v := os.Getenv("DB_PATH"); v != "" {
		cfg.DBPath = v
	}
	if v := os.Getenv("LOG_FILE"); v != "" {
		cfg.LogFile = v
	}
}

// Validate 校验配置项合法性，在启动早期暴露明显的配置错误。
func (c *Config) Validate() error {
	port, err := strconv.Atoi(c.Port)
	if err != nil {
		return fmt.Errorf("端口 %q 不是合法数字: %w", c.Port, err)
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("端口 %d 超出有效范围 1-65535", port)
	}
	return nil
}
