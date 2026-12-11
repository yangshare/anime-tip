package config

import (
	"os"
	"path/filepath"
	"testing"
)

// configKeys 是全部可经环境变量 / .env 设置的配置键。
var configKeys = []string{
	"PORT", "CHECK_CRON", "SERVER_CHAN_KEY", "VOD_BASE_URL",
	"VOD_DETAIL_URL", "DB_PATH", "LOG_FILE", "ENV_FILE",
}

// isolateEnv 在每个用例开始前移除全部配置键，结束后恢复原值。
//
// 这里不能用 t.Setenv(k, "")：godotenv 对"已存在的键"（即使值为空）一律不覆盖，
// 置空会把被测 .env 的值也挡在门外；同时 godotenv.Load 内部用 os.Setenv 写进程
// 环境，不受 t.Setenv 追踪，上个用例写入的值（如 PORT=9090）会泄漏到下个用例。
// 因此必须真正 Unsetenv，并在用例结束后恢复原始状态。
func isolateEnv(t *testing.T) {
	t.Helper()
	for _, k := range configKeys {
		old, had := os.LookupEnv(k)
		os.Unsetenv(k)
		t.Cleanup(func() {
			if had {
				os.Setenv(k, old)
			} else {
				os.Unsetenv(k)
			}
		})
	}
}

func writeTempEnvFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatalf("写入临时 .env 失败: %v", err)
	}
	return p
}

// 没有 .env、没有环境变量时，全部使用内置默认值。
func TestLoad_defaultsWithoutEnvFile(t *testing.T) {
	t.Chdir(t.TempDir())
	isolateEnv(t)

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("期望无错，得到: %v", err)
	}
	if cfg.Port != "8080" {
		t.Errorf("Port 期望 8080，得到 %s", cfg.Port)
	}
	if cfg.CheckCron != "0 * * * *" {
		t.Errorf("CheckCron 期望默认值，得到 %s", cfg.CheckCron)
	}
	if cfg.VodBaseURL != "https://cj.lziapi.com" {
		t.Errorf("VodBaseURL 期望默认值 https://cj.lziapi.com，得到 %s", cfg.VodBaseURL)
	}
	if cfg.DBPath != "anime-tip.db" {
		t.Errorf("DBPath 期望默认值，得到 %s", cfg.DBPath)
	}
	if cfg.LogFile != "logs/anime-tip.log" {
		t.Errorf("LogFile 期望默认值，得到 %s", cfg.LogFile)
	}
	if cfg.ServerChanKey != "" {
		t.Errorf("ServerChanKey 期望空，得到 %s", cfg.ServerChanKey)
	}
}

// 显式指定的 .env 覆盖默认值（含含空格的值，如 cron 表达式）。
func TestLoad_envFileOverridesDefaults(t *testing.T) {
	isolateEnv(t)
	p := writeTempEnvFile(t, "PORT=9090\nCHECK_CRON=*/30 * * * *\nSERVER_CHAN_KEY=env-file-key\nVOD_BASE_URL=https://example.com\nVOD_DETAIL_URL={base}/d/{id}.html\nDB_PATH=/data/anime-tip.db\nLOG_FILE=/tmp/anime-tip.log\n")

	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("期望无错，得到: %v", err)
	}
	if cfg.Port != "9090" {
		t.Errorf("Port 期望 9090，得到 %s", cfg.Port)
	}
	if cfg.CheckCron != "*/30 * * * *" {
		t.Errorf("CheckCron 期望 */30 * * * *，得到 %q", cfg.CheckCron)
	}
	if cfg.ServerChanKey != "env-file-key" {
		t.Errorf("ServerChanKey 期望 env-file-key，得到 %s", cfg.ServerChanKey)
	}
	if cfg.VodBaseURL != "https://example.com" {
		t.Errorf("VodBaseURL 期望 https://example.com，得到 %s", cfg.VodBaseURL)
	}
	if cfg.VodDetailURL != "{base}/d/{id}.html" {
		t.Errorf("VodDetailURL 期望模板值，得到 %s", cfg.VodDetailURL)
	}
	if cfg.DBPath != "/data/anime-tip.db" {
		t.Errorf("DBPath 期望 /data/anime-tip.db，得到 %s", cfg.DBPath)
	}
	if cfg.LogFile != "/tmp/anime-tip.log" {
		t.Errorf("LogFile 期望 /tmp/anime-tip.log，得到 %s", cfg.LogFile)
	}
}

// 工作目录下的默认 .env 会被自动加载（不指定任何路径）。
func TestLoad_defaultDotEnvInWorkingDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("PORT=8081\n"), 0o600); err != nil {
		t.Fatalf("写入 .env 失败: %v", err)
	}
	t.Chdir(dir)
	isolateEnv(t)

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("期望无错，得到: %v", err)
	}
	if cfg.Port != "8081" {
		t.Errorf("Port 期望来自工作目录 .env 的 8081，得到 %s", cfg.Port)
	}
}

// 进程环境变量优先级高于 .env。
func TestLoad_processEnvBeatsEnvFile(t *testing.T) {
	isolateEnv(t)
	t.Setenv("PORT", "3000")
	p := writeTempEnvFile(t, "PORT=9090\nSERVER_CHAN_KEY=file-key\n")

	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("期望无错，得到: %v", err)
	}
	if cfg.Port != "3000" {
		t.Errorf("Port 期望被环境变量覆盖为 3000，得到 %s", cfg.Port)
	}
	if cfg.ServerChanKey != "file-key" {
		t.Errorf("未被环境变量设置的键应由 .env 提供，期望 file-key，得到 %s", cfg.ServerChanKey)
	}
}

// .env 中的空值不覆盖默认值。
func TestLoad_emptyEnvFileValueKeepsDefault(t *testing.T) {
	isolateEnv(t)
	p := writeTempEnvFile(t, "PORT=\nSERVER_CHAN_KEY=\n")

	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("期望无错，得到: %v", err)
	}
	if cfg.Port != "8080" {
		t.Errorf("空值不应覆盖默认值，Port 期望 8080，得到 %s", cfg.Port)
	}
	if cfg.ServerChanKey != "" {
		t.Errorf("ServerChanKey 期望空，得到 %s", cfg.ServerChanKey)
	}
}

// ENV_FILE 环境变量指定 .env 路径。
func TestLoad_envFilePathFromEnvVar(t *testing.T) {
	t.Chdir(t.TempDir())
	isolateEnv(t)
	p := writeTempEnvFile(t, "PORT=8181\n")
	t.Setenv("ENV_FILE", p)

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("期望无错，得到: %v", err)
	}
	if cfg.Port != "8181" {
		t.Errorf("Port 期望 8181，得到 %s", cfg.Port)
	}
}

// 显式指定的 .env 路径不存在时，不报错（降级到默认值 + 环境变量）。
func TestLoad_explicitPathMissingFallsBack(t *testing.T) {
	isolateEnv(t)
	t.Setenv("PORT", "5555")

	cfg, err := Load(filepath.Join(t.TempDir(), "no-such.env"))
	if err != nil {
		t.Fatalf("显式路径不存在应降级而非报错，得到: %v", err)
	}
	if cfg.Port != "5555" {
		t.Errorf("Port 期望由环境变量 5555 提供，得到 %s", cfg.Port)
	}
}

// .env 解析失败应返回错误（fail-fast）。
func TestLoad_invalidEnvFileReturnsError(t *testing.T) {
	isolateEnv(t)
	// 变量名含非法字符 '-'，godotenv 解析报错
	p := writeTempEnvFile(t, "BAD-KEY=1\n")

	if _, err := Load(p); err == nil {
		t.Fatal("期望解析失败返回错误，得到 nil")
	}
}

// Windows 手写的 CRLF 行尾能被正确解析。
func TestLoad_crlfEnvFile(t *testing.T) {
	isolateEnv(t)
	p := writeTempEnvFile(t, "PORT=9091\r\nCHECK_CRON=0 9 * * *\r\n")

	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("期望无错，得到: %v", err)
	}
	if cfg.Port != "9091" {
		t.Errorf("Port 期望 9091，得到 %s", cfg.Port)
	}
	if cfg.CheckCron != "0 9 * * *" {
		t.Errorf("CheckCron 期望 0 9 * * *，得到 %q", cfg.CheckCron)
	}
}

// 已移除的兼容别名不再被读取（回归保护）。
func TestLoad_removedAliasesIgnored(t *testing.T) {
	t.Chdir(t.TempDir())
	isolateEnv(t)
	t.Setenv("CHECK_INTERVAL", "*/5 * * * *")
	t.Setenv("KEKE9_BASE_URL", "https://legacy.example.com")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("期望无错，得到: %v", err)
	}
	if cfg.CheckCron != "0 * * * *" {
		t.Errorf("CHECK_INTERVAL 应被忽略，CheckCron 期望默认值，得到 %s", cfg.CheckCron)
	}
	if cfg.VodBaseURL != "https://cj.lziapi.com" {
		t.Errorf("KEKE9_BASE_URL 应被忽略，VodBaseURL 期望默认值，得到 %s", cfg.VodBaseURL)
	}
}

func TestValidate_portValid(t *testing.T) {
	cases := []string{"1", "8080", "65535"}
	for _, p := range cases {
		if err := (&Config{Port: p}).Validate(); err != nil {
			t.Errorf("端口 %s 应合法，得到: %v", p, err)
		}
	}
}

func TestValidate_portInvalid(t *testing.T) {
	cases := []string{"0", "65536", "999999", "abc", "-1", ""}
	for _, p := range cases {
		if err := (&Config{Port: p}).Validate(); err == nil {
			t.Errorf("端口 %q 应非法，但 Validate 返回 nil", p)
		}
	}
}
