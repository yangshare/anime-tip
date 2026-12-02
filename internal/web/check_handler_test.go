package web

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/user/anime-tip/internal/crawler"
	"github.com/user/anime-tip/internal/model"
	"github.com/user/anime-tip/internal/scheduler"
	"github.com/user/anime-tip/internal/store"
)

func newCheckTestHandler(t *testing.T, baseURL string) *Handler {
	t.Helper()
	db, err := store.InitDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	cr := crawler.NewClient(baseURL, "")
	sched := scheduler.New(db, cr)
	return NewHandler(db, cr, sched)
}

func callTriggerCheck(h *Handler) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/check", nil)
	h.TriggerCheck(c)
	return w
}

// 手动检查：检查正常完成（空关注列表，不发请求）→ 200 + message。
func TestTriggerCheck_success(t *testing.T) {
	h := newCheckTestHandler(t, "http://127.0.0.1:9")

	w := callTriggerCheck(h)
	if w.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "检查完成") {
		t.Fatalf("body 应包含「检查完成」，得到 %s", w.Body.String())
	}
}

// 手动检查：数据源不可达导致全部番获取失败 → 500 + 具体错误。
// 此前恒 200「已在后台启动」，页面上永远看不到检查失败。
func TestTriggerCheck_reportsFailure(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer dead.Close()

	h := newCheckTestHandler(t, dead.URL)
	if err := store.CreateAnime(h.db, &model.Anime{VodID: 1, Name: "x", CurrentRemarks: "更新至第5集"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	w := callTriggerCheck(h)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("状态码 = %d, 期望 500, body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "全部失败") {
		t.Fatalf("body 应包含「全部失败」，得到 %s", w.Body.String())
	}
}

// 手动检查撞上正在执行的检查（TryLock 拒绝）→ 409 冲突而非 500「检查失败」：
// 这是并发保护，不是故障，页面不应误导用户以为检查出了问题。
func TestTriggerCheck_conflict(t *testing.T) {
	hit := make(chan struct{})
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit <- struct{}{} // 通知测试：第一轮已进入详情请求（锁已被占住）
		<-release
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer slow.Close()
	defer close(release) // 先于 slow.Close() 执行（LIFO），放行被阻塞的第一轮

	h := newCheckTestHandler(t, slow.URL)
	if err := store.CreateAnime(h.db, &model.Anime{VodID: 1, Name: "x", CurrentRemarks: "更新至第5集"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 后台先启动一轮慢检查，阻塞在第一个番的详情请求上（持锁中）
	go func() { _ = h.scheduler.CheckUpdates() }()
	<-hit

	w := callTriggerCheck(h)
	if w.Code != http.StatusConflict {
		t.Fatalf("状态码 = %d, 期望 409, body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "正在进行") {
		t.Fatalf("body 应提示「正在进行」，得到 %s", w.Body.String())
	}
}
