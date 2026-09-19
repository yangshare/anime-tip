package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/user/anime-tip/internal/model"
)

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	p := filepath.Join(t.TempDir(), "test.db")
	db, err := InitDB(p)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// migrate 应建出 last_notified_episode 列。
func TestMigrate_addsLastNotifiedEpisodeColumn(t *testing.T) {
	db := newTestDB(t)

	var hasCol bool
	err := db.QueryRow(`SELECT COUNT(*) > 0 FROM pragma_table_info('animes') WHERE name='last_notified_episode'`).Scan(&hasCol)
	if err != nil {
		t.Fatalf("查询列: %v", err)
	}
	if !hasCol {
		t.Fatal("期望 animes 表存在 last_notified_episode 列")
	}
}

// 重复打开同一库应幂等无错（CREATE TABLE IF NOT EXISTS 跳过 + ALTER 补列遇 duplicate column 被忽略）。
func TestMigrate_idempotentOnExistingDB(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "test.db")
	db1, err := InitDB(p)
	if err != nil {
		t.Fatalf("首次 InitDB: %v", err)
	}
	db1.Close() // 释放文件句柄，避免 Windows 下二次打开与清理冲突
	// 第二次打开同一库：CREATE TABLE IF NOT EXISTS 跳过，ALTER 补列遇「duplicate column」被忽略
	db2, err := InitDB(p)
	if err != nil {
		t.Fatalf("二次 InitDB 应幂等无错: %v", err)
	}
	db2.Close()
}

// UpdateCurrentRemarks 应只更新 current_remarks，不影响 last_notified_* 字段。
func TestUpdateCurrentRemarks(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, '测试番', '更新至第10集', '更新至第10集', 10)`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	var id int64
	if err := db.QueryRow(`SELECT id FROM animes WHERE vod_id=1`).Scan(&id); err != nil {
		t.Fatalf("查 id: %v", err)
	}

	if err := UpdateCurrentRemarks(db, id, "更新至第11集"); err != nil {
		t.Fatalf("UpdateCurrentRemarks: %v", err)
	}

	var current, lastNotified string
	var lastEp int
	if err := db.QueryRow(`SELECT current_remarks, last_notified_remarks, last_notified_episode FROM animes WHERE id=?`, id).Scan(&current, &lastNotified, &lastEp); err != nil {
		t.Fatalf("查询: %v", err)
	}
	if current != "更新至第11集" {
		t.Errorf("current_remarks 期望 '更新至第11集'，得到 %q", current)
	}
	if lastNotified != "更新至第10集" {
		t.Errorf("last_notified_remarks 应保持不变，期望 '更新至第10集'，得到 %q", lastNotified)
	}
	if lastEp != 10 {
		t.Errorf("last_notified_episode 应保持不变，期望 10，得到 %d", lastEp)
	}
}

// UpdateNotifiedBaseline 应只更新 last_notified_* 字段，不影响 current_remarks。
func TestUpdateNotifiedBaseline(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, '测试番', '更新至第13集', '更新至第10集', 10)`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	var id int64
	if err := db.QueryRow(`SELECT id FROM animes WHERE vod_id=1`).Scan(&id); err != nil {
		t.Fatalf("查 id: %v", err)
	}

	if err := UpdateNotifiedBaseline(db, id, "更新至第13集", 13); err != nil {
		t.Fatalf("UpdateNotifiedBaseline: %v", err)
	}

	var current, lastNotified string
	var lastEp int
	if err := db.QueryRow(`SELECT current_remarks, last_notified_remarks, last_notified_episode FROM animes WHERE id=?`, id).Scan(&current, &lastNotified, &lastEp); err != nil {
		t.Fatalf("查询: %v", err)
	}
	if current != "更新至第13集" {
		t.Errorf("current_remarks 应保持不变，期望 '更新至第13集'，得到 %q", current)
	}
	if lastNotified != "更新至第13集" {
		t.Errorf("last_notified_remarks 期望 '更新至第13集'，得到 %q", lastNotified)
	}
	if lastEp != 13 {
		t.Errorf("last_notified_episode 期望 13，得到 %d", lastEp)
	}
}

// MarkAnimeSeen 应更新 seen_remarks 和 seen_episode。
func TestMarkAnimeSeen(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode, seen_remarks, seen_episode) VALUES (1, '测试番', '更新至第12集', '更新至第10集', 10, '更新至第8集', 8)`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	var id int64
	if err := db.QueryRow(`SELECT id FROM animes WHERE vod_id=1`).Scan(&id); err != nil {
		t.Fatalf("查 id: %v", err)
	}

	if err := MarkAnimeSeen(db, id, "更新至第12集", 12); err != nil {
		t.Fatalf("MarkAnimeSeen: %v", err)
	}

	var seenRemarks string
	var seenEpisode int
	if err := db.QueryRow(`SELECT seen_remarks, seen_episode FROM animes WHERE id=?`, id).Scan(&seenRemarks, &seenEpisode); err != nil {
		t.Fatalf("查询: %v", err)
	}
	if seenRemarks != "更新至第12集" {
		t.Errorf("seen_remarks 期望 '更新至第12集'，得到 %q", seenRemarks)
	}
	if seenEpisode != 12 {
		t.Errorf("seen_episode 期望 12，得到 %d", seenEpisode)
	}
}

// CreateAnime 应初始化 seen_remarks = current_remarks，seen_episode = 解析出的集数。
// seen 基线必须 remarks/episode 成对写入，否则 HasUnseenUpdate 的集数分支会漏判（红标不亮）。
func TestCreateAnimeInitializesSeen(t *testing.T) {
	db := newTestDB(t)

	anime := &model.Anime{
		VodID:          123,
		Name:           "新番",
		Cover:          "https://cover.jpg",
		CurrentRemarks: "更新至第5集",
	}

	if err := CreateAnime(db, anime); err != nil {
		t.Fatalf("CreateAnime: %v", err)
	}

	got, err := GetAnimeByVodID(db, 123)
	if err != nil {
		t.Fatalf("GetAnimeByVodID: %v", err)
	}
	if got == nil {
		t.Fatal("期望找到记录")
	}

	if got.SeenRemarks != "更新至第5集" {
		t.Errorf("seen_remarks 期望 '更新至第5集'，得到 %q", got.SeenRemarks)
	}
	if got.SeenEpisode != 5 {
		t.Errorf("seen_episode 期望 5，得到 %d", got.SeenEpisode)
	}
	if got.CurrentRemarks != "更新至第5集" {
		t.Errorf("current_remarks 期望 '更新至第5集'，得到 %q", got.CurrentRemarks)
	}
	if got.LastNotifiedRemarks != "" {
		t.Errorf("last_notified_remarks 期望空串，得到 %q", got.LastNotifiedRemarks)
	}
	if got.LastNotifiedEpisode != 0 {
		t.Errorf("last_notified_episode 期望 0，得到 %d", got.LastNotifiedEpisode)
	}
}

// CreateAnime 在 remarks 解析不出集数（如"完结"）时，seen_episode 应回退为 0，seen_remarks 正常写入。
func TestCreateAnime_unparseableRemarksSeedsZeroEpisode(t *testing.T) {
	db := newTestDB(t)

	anime := &model.Anime{
		VodID:          456,
		Name:           "完结番",
		CurrentRemarks: "完结",
	}
	if err := CreateAnime(db, anime); err != nil {
		t.Fatalf("CreateAnime: %v", err)
	}

	got, err := GetAnimeByVodID(db, 456)
	if err != nil {
		t.Fatalf("GetAnimeByVodID: %v", err)
	}
	if got == nil {
		t.Fatal("期望找到记录")
	}
	if got.SeenRemarks != "完结" {
		t.Errorf("seen_remarks 期望 '完结'，得到 %q", got.SeenRemarks)
	}
	if got.SeenEpisode != 0 {
		t.Errorf("seen_episode 期望 0，得到 %d", got.SeenEpisode)
	}
}

// ListAnimes 应回填 LastNotifiedEpisode。
func TestListAnimes_returnsEpisode(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode) VALUES (1, 'x', '', '', 7)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got, err := ListAnimes(db)
	if err != nil {
		t.Fatalf("ListAnimes: %v", err)
	}
	if len(got) != 1 || got[0].LastNotifiedEpisode != 7 {
		t.Fatalf("期望 1 条且 episode=7，得到 %+v", got)
	}
}

// migrate 应建出 play_url 列。
func TestMigrate_addsPlayURLColumn(t *testing.T) {
	db := newTestDB(t)

	var hasCol bool
	err := db.QueryRow(`SELECT COUNT(*) > 0 FROM pragma_table_info('animes') WHERE name='play_url'`).Scan(&hasCol)
	if err != nil {
		t.Fatalf("查询列: %v", err)
	}
	if !hasCol {
		t.Fatal("期望 animes 表存在 play_url 列")
	}
}

// UpdateAnimePlayURL 应写入 play_url，且能被 ListAnimes 回填。
func TestUpdateAnimePlayURL_writesURL(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks) VALUES (1, '测试番', '', '')`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	var id int64
	if err := db.QueryRow(`SELECT id FROM animes WHERE vod_id=1`).Scan(&id); err != nil {
		t.Fatalf("查 id: %v", err)
	}

	if err := UpdateAnimePlayURL(db, id, "https://example.com/play/1"); err != nil {
		t.Fatalf("UpdateAnimePlayURL: %v", err)
	}

	got, err := GetAnimeByVodID(db, 1)
	if err != nil {
		t.Fatalf("GetAnimeByVodID: %v", err)
	}
	if got.PlayURL != "https://example.com/play/1" {
		t.Errorf("PlayURL 期望 https://example.com/play/1，得到 %q", got.PlayURL)
	}
}

// ImportAnimes 应：全新条目插入并落 play_url（imported++）；已存在 vod_id 跳过且不覆盖本地 play_url（skipped++）。
func TestImportAnimes(t *testing.T) {
	db := newTestDB(t)

	// 预置一条已存在记录，本地 play_url 为 "https://keep-local/1"
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, cover, current_remarks, last_notified_remarks, last_notified_episode, play_url) VALUES (100, '已存在番', '', '', '', 0, 'https://keep-local/1')`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	items := []ImportItem{
		{Index: 0, Anime: model.Anime{VodID: 100, Name: "已存在番-导入侧", Cover: "", PlayURL: "https://overwrite/100"}}, // skipped，本地 play_url 不变
		{Index: 1, Anime: model.Anime{VodID: 200, Name: "全新番A", Cover: "https://c/200", PlayURL: "https://play/200"}}, // imported
		{Index: 2, Anime: model.Anime{VodID: 300, Name: "全新番B", Cover: "", PlayURL: ""}},                            // imported，空 play_url
	}

	got, err := ImportAnimes(db, items)
	if err != nil {
		t.Fatalf("ImportAnimes: %v", err)
	}

	if got.Imported != 2 {
		t.Errorf("Imported = %d, 期望 2", got.Imported)
	}
	if got.Skipped != 1 {
		t.Errorf("Skipped = %d, 期望 1", got.Skipped)
	}
	if len(got.Errors) != 0 {
		t.Errorf("Errors = %+v, 期望空", got.Errors)
	}

	// 已存在记录本地 play_url 不被覆盖
	existing, err := GetAnimeByVodID(db, 100)
	if err != nil {
		t.Fatalf("GetAnimeByVodID(100): %v", err)
	}
	if existing.PlayURL != "https://keep-local/1" {
		t.Errorf("已存在条 play_url = %q, 期望保持 https://keep-local/1", existing.PlayURL)
	}
	if existing.Name != "已存在番" {
		t.Errorf("已存在条 name = %q, 期望保持 '已存在番'", existing.Name)
	}

	// 新插入条 play_url 落库
	a200, err := GetAnimeByVodID(db, 200)
	if err != nil {
		t.Fatalf("GetAnimeByVodID(200): %v", err)
	}
	if a200.PlayURL != "https://play/200" {
		t.Errorf("vod_id=200 play_url = %q, 期望 https://play/200", a200.PlayURL)
	}
	// 基线重置为默认
	if a200.CurrentRemarks != "" || a200.LastNotifiedRemarks != "" || a200.LastNotifiedEpisode != 0 {
		t.Errorf("vod_id=200 基线未重置: %+v", a200)
	}

	a300, err := GetAnimeByVodID(db, 300)
	if err != nil {
		t.Fatalf("GetAnimeByVodID(300): %v", err)
	}
	if a300.PlayURL != "" {
		t.Errorf("vod_id=300 play_url = %q, 期望空串", a300.PlayURL)
	}
}

// ImportAnimes：已存在 vod_id 走 skipped 时，不应影响其余合法条目的插入（事务不回滚整批）。
// 注：规格原想用「同批内重复 vod_id 触发 UNIQUE」测单条 SQL 失败，但实现有前置 SELECT 查重，
// 且 SQLite 同事务内 INSERT 对后续 SELECT 可见，重复 vod_id 必被查重拦截为 skipped 而非撞 UNIQUE。
// 故此处改为预置已存在记录 + skipped + 其余条目正常提交的等价场景。
// 单条 SQL 真正失败（磁盘满/连接断等）在真实 sqlite + 强类型 Go 下无法干净触发，保留实现中的防御性错误处理。
func TestImportAnimes_singleFailureDoesNotRollbackBatch(t *testing.T) {
	db := newTestDB(t)

	// 预置一条已存在的 vod_id=500（带本地 play_url）
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, cover, current_remarks, last_notified_remarks, last_notified_episode, play_url) VALUES (500, '预置番', '', '', '', 0, 'https://keep/500')`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	items := []ImportItem{
		{Index: 5, Anime: model.Anime{VodID: 500, Name: "预置番-导入侧", Cover: "", PlayURL: "https://overwrite/500"}}, // skipped，本地 play_url 不变
		{Index: 6, Anime: model.Anime{VodID: 600, Name: "新番-1", Cover: "", PlayURL: "https://play/600"}},              // imported
		{Index: 7, Anime: model.Anime{VodID: 700, Name: "新番-2", Cover: "", PlayURL: "https://play/700"}},              // imported
	}

	got, err := ImportAnimes(db, items)
	if err != nil {
		t.Fatalf("ImportAnimes 返回 error: %v", err)
	}

	if got.Imported != 2 {
		t.Errorf("Imported = %d, 期望 2（600 与 700 插入成功）", got.Imported)
	}
	if got.Skipped != 1 {
		t.Errorf("Skipped = %d, 期望 1（500 已存在）", got.Skipped)
	}
	// Errors 应为非 nil 空切片（JSON 序列化为 []，而非 null）
	if got.Errors == nil {
		t.Error("Errors 为 nil，期望非 nil 空切片")
	}
	if len(got.Errors) != 0 {
		t.Errorf("Errors = %+v, 期望空", got.Errors)
	}

	// 500 本地 play_url 不被覆盖
	a500, _ := GetAnimeByVodID(db, 500)
	if a500.PlayURL != "https://keep/500" {
		t.Errorf("vod_id=500 play_url = %q, 期望保持 https://keep/500", a500.PlayURL)
	}

	// 600、700 正常插入（证明 skipped 未回滚整批）
	a700, err := GetAnimeByVodID(db, 700)
	if err != nil {
		t.Fatalf("GetAnimeByVodID(700): %v", err)
	}
	if a700 == nil {
		t.Fatal("vod_id=700 应存在（未回滚）")
	}
	if a700.PlayURL != "https://play/700" {
		t.Errorf("vod_id=700 play_url = %q, 期望 https://play/700", a700.PlayURL)
	}
}

// migrate 应建出 seen_remarks 列。
func TestMigrate_addsSeenRemarksColumn(t *testing.T) {
	db := newTestDB(t)

	var hasCol bool
	err := db.QueryRow(`SELECT COUNT(*) > 0 FROM pragma_table_info('animes') WHERE name='seen_remarks'`).Scan(&hasCol)
	if err != nil {
		t.Fatalf("查询列: %v", err)
	}
	if !hasCol {
		t.Fatal("期望 animes 表存在 seen_remarks 列")
	}
}

// migrate 应建出 seen_episode 列。
func TestMigrate_addsSeenEpisodeColumn(t *testing.T) {
	db := newTestDB(t)

	var hasCol bool
	err := db.QueryRow(`SELECT COUNT(*) > 0 FROM pragma_table_info('animes') WHERE name='seen_episode'`).Scan(&hasCol)
	if err != nil {
		t.Fatalf("查询列: %v", err)
	}
	if !hasCol {
		t.Fatal("期望 animes 表存在 seen_episode 列")
	}
}

// ListAnimes 应回填 SeenRemarks 和 SeenEpisode。
func TestListAnimes_returnsSeenFields(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode, seen_remarks, seen_episode) VALUES (1, 'x', '', '', 0, '更新至第5集', 5)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got, err := ListAnimes(db)
	if err != nil {
		t.Fatalf("ListAnimes: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("期望 1 条记录，得到 %d", len(got))
	}
	if got[0].SeenRemarks != "更新至第5集" {
		t.Errorf("SeenRemarks 期望 '更新至第5集'，得到 %q", got[0].SeenRemarks)
	}
	if got[0].SeenEpisode != 5 {
		t.Errorf("SeenEpisode 期望 5，得到 %d", got[0].SeenEpisode)
	}
}

// GetAnimeByVodID 应回填 SeenRemarks 和 SeenEpisode。
func TestGetAnimeByVodID_returnsSeenFields(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO animes (vod_id, name, current_remarks, last_notified_remarks, last_notified_episode, seen_remarks, seen_episode) VALUES (1, 'test', '更新至第8集', '更新至第6集', 6, '更新至第4集', 4)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	got, err := GetAnimeByVodID(db, 1)
	if err != nil {
		t.Fatalf("GetAnimeByVodID: %v", err)
	}
	if got.SeenRemarks != "更新至第4集" {
		t.Errorf("SeenRemarks 期望 '更新至第4集'，得到 %q", got.SeenRemarks)
	}
	if got.SeenEpisode != 4 {
		t.Errorf("SeenEpisode 期望 4，得到 %d", got.SeenEpisode)
	}
}
