package scheduler

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user/anime-tip/internal/crawler"
	"github.com/user/anime-tip/internal/store"
)

// stubVodServer 返回一个模拟苹果 CMS vod 接口的 server，固定返回 vod_id=1 的 remarks。
func stubVodServer(t *testing.T, remarks string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"code":1,"msg":"","list":[{"vod_id":1,"vod_name":"x","vod_remarks":"` + remarks + `"}]}`
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}))
}

func newTestScheduler(t *testing.T, baseURL string) (*Scheduler, *sql.DB) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "test.db")
	db, err := store.InitDB(p)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	cr := crawler.NewClient(baseURL, "")
	return New(db, cr), db
}

// 首次关注：基线空 → 不应推送（无更新），但应建基线（last_notified_remarks/episode 被推进）。
// 该路径不触发 Server 配推送，避免外网依赖。
func TestCheckUpdates_firstTrackBuildsBaselineNoNotify(t *testing.T) {
	srv := stubVodServer(t, "更新至第5集")
	defer srv.Close()

	sched, db := newTestScheduler(t, srv.URL)
	// seed 一条基线空的关注记录
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, 'x', '', '', 0)`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 未配置 server_chan_key，若误推送会因 key 为空报错；此处期望无更新故不推送、无错
	if err := sched.CheckUpdates(); err != nil {
		t.Fatalf("首次检查不应报错: %v", err)
	}

	// 基线应被建立：last_notified_remarks 推进到最新，episode=5
	var remarks string
	var ep int
	if err := db.QueryRow(`SELECT last_notified_remarks, last_notified_episode FROM animes WHERE vod_id=1`).Scan(&remarks, &ep); err != nil {
		t.Fatalf("查基线: %v", err)
	}
	if remarks != "更新至第5集" {
		t.Errorf("基线 remarks 期望 推进到 更新至第5集，得到 %q", remarks)
	}
	if ep != 5 {
		t.Errorf("基线 episode 期望 5，得到 %d", ep)
	}
}

// 集数前进：第二轮 baseEpisode=5 → 6 应触发推送；因无 server_chan_key 推送会失败，
// 此时基线必须保持不变（不推进），验证「推送成功后才落库」。
func TestCheckUpdates_pushFailureKeepsBaseline(t *testing.T) {
	srv := stubVodServer(t, "更新至第6集")
	defer srv.Close()

	sched, db := newTestScheduler(t, srv.URL)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, 'x', '更新至第5集', '更新至第5集', 5)`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	err := sched.CheckUpdates()
	if err == nil {
		t.Fatal("期望推送失败返回 error（无 server_chan_key），得到 nil")
	}

	// 推送失败 → 基线保持 5，未被推进到 6
	var ep int
	if err := db.QueryRow(`SELECT last_notified_episode FROM animes WHERE vod_id=1`).Scan(&ep); err != nil {
		t.Fatalf("查基线: %v", err)
	}
	if ep != 5 {
		t.Errorf("推送失败时基线应保持 5，得到 %d", ep)
	}
}

// 推送失败时，current_remarks 仍应更新（与推送解耦）。
// 验证规格核心：抓到新值即写 current_remarks，不受推送成败影响。
func TestCheckUpdates_pushFailureStillUpdatesCurrent(t *testing.T) {
	srv := stubVodServer(t, "更新至第6集")
	defer srv.Close()

	sched, db := newTestScheduler(t, srv.URL)
	// 初始状态：current_remarks="更新至第5集"，基线也是5集
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, 'x', '更新至第5集', '更新至第5集', 5)`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 推送会失败（无 server_chan_key）
	err := sched.CheckUpdates()
	if err == nil {
		t.Fatal("期望推送失败返回 error（无 server_chan_key），得到 nil")
	}

	// 推送失败 → current_remarks 仍应更新到最新抓取值
	var current string
	if err := db.QueryRow(`SELECT current_remarks FROM animes WHERE vod_id=1`).Scan(&current); err != nil {
		t.Fatalf("查 current_remarks: %v", err)
	}
	if current != "更新至第6集" {
		t.Errorf("推送失败时 current_remarks 应更新到 更新至第6集，得到 %q", current)
	}

	// 推送失败 → 通知基线不应推进
	var lastRemarks string
	var lastEp int
	if err := db.QueryRow(`SELECT last_notified_remarks, last_notified_episode FROM animes WHERE vod_id=1`).Scan(&lastRemarks, &lastEp); err != nil {
		t.Fatalf("查基线: %v", err)
	}
	if lastRemarks != "更新至第5集" || lastEp != 5 {
		t.Errorf("推送失败时基线应保持 (更新至第5集, 5)，得到 (%q, %d)", lastRemarks, lastEp)
	}
}

// ---- 定时检查失败提醒（Server 酱）----

// stubCheckNotifier 记录 SendCheckFailure 调用，供状态机测试断言。
type stubCheckNotifier struct {
	calls []string
	ret   error
}

func (n *stubCheckNotifier) SendCheckFailure(err error) error {
	n.calls = append(n.calls, err.Error())
	return n.ret
}

func deadVodServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
}

// 本轮所有番的详情获取都失败 → CheckUpdates 必须返回错误。这是
// 「定时检查失败推送提醒」与「手动检查页面可见错误」的判定基础：
// 此前逐番跳过静默返回 nil，数据源整个挂掉时页面与定时任务都无从感知。
func TestCheckUpdates_allFetchFailedReturnsError(t *testing.T) {
	dead := deadVodServer(t)
	defer dead.Close()

	sched, db := newTestScheduler(t, dead.URL)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, 'x', '更新至第5集', '更新至第5集', 5)`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	err := sched.CheckUpdates()
	if err == nil {
		t.Fatal("全部番获取失败时应返回 error，得到 nil")
	}
	if !strings.Contains(err.Error(), "全部失败") {
		t.Fatalf("错误信息应包含「全部失败」，得到 %q", err.Error())
	}
}

// 关注列表为空时，即使数据源不通也不算失败（无事可查）。
func TestCheckUpdates_emptyListNoError(t *testing.T) {
	dead := deadVodServer(t)
	defer dead.Close()

	sched, _ := newTestScheduler(t, dead.URL)
	if err := sched.CheckUpdates(); err != nil {
		t.Fatalf("空列表不应报错，得到: %v", err)
	}
}

// 状态机：失败首轮推送 → 连续失败不重复 → 恢复复位 → 再次失败再推送。
func TestRunScheduledCheck_pushesOncePerFailureStreak(t *testing.T) {
	dead := deadVodServer(t)
	defer dead.Close()

	sched, db := newTestScheduler(t, dead.URL)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, 'x', '更新至第5集', '更新至第5集', 5)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	stub := &stubCheckNotifier{}
	sched.newNotifier = func(sendKey string) checkFailureNotifier { return stub }
	// 通知路径要求已配置 key（空 key 时跳过推送）
	if err := store.SetSetting(db, "server_chan_key", "test-key"); err != nil {
		t.Fatalf("seed key: %v", err)
	}

	sched.runScheduledCheck()
	if len(stub.calls) != 1 {
		t.Fatalf("失败首轮应推送 1 次，实际 %d 次", len(stub.calls))
	}

	sched.runScheduledCheck()
	if len(stub.calls) != 1 {
		t.Fatalf("连续失败不应重复推送，实际已推 %d 次", len(stub.calls))
	}

	// 恢复正常 → 复位
	live := stubVodServer(t, "更新至第5集")
	defer live.Close()
	sched.crawler = crawler.NewClient(live.URL, "")
	sched.runScheduledCheck()
	if sched.lastCheckFailed.Load() {
		t.Fatal("恢复正常后 lastCheckFailed 应复位为 false")
	}

	// 再次失败 → 再推送
	sched.crawler = crawler.NewClient(dead.URL, "")
	sched.runScheduledCheck()
	if len(stub.calls) != 2 {
		t.Fatalf("恢复后再次失败应再次推送（共 2 次），实际 %d 次", len(stub.calls))
	}
}

// 推送本身失败 → 不置位，下轮重试。
func TestRunScheduledCheck_pushErrorRetriesNextRound(t *testing.T) {
	dead := deadVodServer(t)
	defer dead.Close()

	sched, db := newTestScheduler(t, dead.URL)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, 'x', '更新至第5集', '更新至第5集', 5)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	stub := &stubCheckNotifier{ret: errors.New("server chan down")}
	sched.newNotifier = func(sendKey string) checkFailureNotifier { return stub }
	if err := store.SetSetting(db, "server_chan_key", "test-key"); err != nil {
		t.Fatalf("seed key: %v", err)
	}

	sched.runScheduledCheck()
	if len(stub.calls) != 1 || sched.lastCheckFailed.Load() {
		t.Fatalf("推送失败不应置位 (calls=%d, marked=%v)", len(stub.calls), sched.lastCheckFailed.Load())
	}

	sched.runScheduledCheck()
	if len(stub.calls) != 2 {
		t.Fatalf("推送失败时下轮应重试（共 2 次），实际 %d 次", len(stub.calls))
	}
}

// 撞锁（手动检查执行中触发定时轮，或上一轮未跑完）→ ErrCheckInProgress
// 属于"跳过本轮"，不是检查失败：定时路径不得因此推送失败提醒、不得置位。
func TestRunScheduledCheck_inProgressSkipsNotify(t *testing.T) {
	dead := deadVodServer(t)
	defer dead.Close()

	sched, db := newTestScheduler(t, dead.URL)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, 'x', '更新至第5集', '更新至第5集', 5)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := store.SetSetting(db, "server_chan_key", "test-key"); err != nil {
		t.Fatalf("seed key: %v", err)
	}
	stub := &stubCheckNotifier{}
	sched.newNotifier = func(sendKey string) checkFailureNotifier { return stub }

	// 模拟另一轮检查持锁
	sched.mu.Lock()
	defer sched.mu.Unlock()

	if err := sched.CheckUpdates(); !errors.Is(err, ErrCheckInProgress) {
		t.Fatalf("锁被占时应返回 ErrCheckInProgress，得到: %v", err)
	}

	sched.runScheduledCheck()
	if len(stub.calls) != 0 {
		t.Fatalf("TryLock 拒绝不是检查失败，不应推送，实际推送 %d 次: %v", len(stub.calls), stub.calls)
	}
	if sched.lastCheckFailed.Load() {
		t.Fatal("跳过轮不应置位失败标志")
	}
}

// 手动检查成功也必须复位失败标志：否则「失败→恢复→手动成功→再次失败」时
// 第二轮故障会被旧标志吞掉，用户收不到提醒。
func TestCheckUpdates_successResetsFailureFlag(t *testing.T) {
	dead := deadVodServer(t)
	defer dead.Close()
	live := stubVodServer(t, "更新至第5集")
	defer live.Close()

	sched, db := newTestScheduler(t, dead.URL)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, 'x', '更新至第5集', '更新至第5集', 5)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	sched.lastCheckFailed.Store(true) // 模拟上一轮定时失败已推送

	// 手动路径：直接调 CheckUpdates（不经 runScheduledCheck），成功应复位
	sched.crawler = crawler.NewClient(live.URL, "")
	if err := sched.CheckUpdates(); err != nil {
		t.Fatalf("手动检查应成功: %v", err)
	}
	if sched.lastCheckFailed.Load() {
		t.Fatal("CheckUpdates 成功后 lastCheckFailed 应复位为 false（手动成功也应算恢复）")
	}
}

// 未配置 SendKey：跳过推送但不置位——用户配好 key 后，下一次失败仍应提醒。
func TestNotifyCheckFailure_emptyKeySkipsWithoutMarking(t *testing.T) {
	sched, _ := newTestScheduler(t, "http://127.0.0.1:9")
	stub := &stubCheckNotifier{}
	sched.newNotifier = func(sendKey string) checkFailureNotifier { return stub }

	sched.notifyCheckFailure(errors.New("数据源不可达"))

	if len(stub.calls) != 0 {
		t.Fatalf("空 key 不应构造推送，实际调用 %d 次", len(stub.calls))
	}
	if sched.lastCheckFailed.Load() {
		t.Fatal("空 key 跳过不应置位，否则配置 key 后首轮故障被吞")
	}
}
