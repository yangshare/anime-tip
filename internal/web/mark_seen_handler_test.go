package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/user/anime-tip/internal/store"
)

func callMarkSeen(t *testing.T, h *Handler, id int64) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: strconv.FormatInt(id, 10)}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/animes/"+strconv.FormatInt(id, 10)+"/seen", nil)
	h.MarkSeen(c)
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body
}

// TestMarkSeen_ok 正常流程：标记已查看，验证返回 200 且 has_unseen_update=false
func TestMarkSeen_ok(t *testing.T) {
	h := newTestHandlerDB(t)
	id := seedAnime(t, h, 200, "测试番A")

	// 先设置 current_remarks 以便有数据可标记
	if err := store.UpdateCurrentRemarks(h.db, id, "更新至第5集"); err != nil {
		t.Fatalf("UpdateCurrentRemarks: %v", err)
	}

	code, body := callMarkSeen(t, h, id)
	if code != http.StatusOK {
		t.Fatalf("状态码 = %d, 期望 200, body=%v", code, body)
	}

	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("响应缺少 data 字段")
	}

	// 验证 has_unseen_update = false
	if data["has_unseen_update"] != false {
		t.Errorf("has_unseen_update = %v, 期望 false", data["has_unseen_update"])
	}

	// 验证数据库已更新 seen_remarks 和 seen_episode
	anime, err := store.GetAnimeByID(h.db, id)
	if err != nil {
		t.Fatalf("GetAnimeByID: %v", err)
	}
	if anime.SeenRemarks != "更新至第5集" {
		t.Errorf("seen_remarks = %q, 期望 '更新至第5集'", anime.SeenRemarks)
	}
	if anime.SeenEpisode != 5 {
		t.Errorf("seen_episode = %d, 期望 5", anime.SeenEpisode)
	}
}

// TestMarkSeen_notFound 不存在的 id 返回 404
func TestMarkSeen_notFound(t *testing.T) {
	h := newTestHandlerDB(t)

	code, body := callMarkSeen(t, h, 99999)
	if code != http.StatusNotFound {
		t.Fatalf("状态码 = %d, 期望 404, body=%v", code, body)
	}
}

// TestMarkSeen_invalidID 非法 id 返回 400
func TestMarkSeen_invalidID(t *testing.T) {
	h := newTestHandlerDB(t)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: "invalid"}}
	c.Request = httptest.NewRequest(http.MethodPost, "/api/animes/invalid/seen", nil)
	h.MarkSeen(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("状态码 = %d, 期望 400", w.Code)
	}
}

// TestMarkSeen_idempotent 连续两次 POST 均返回 200
func TestMarkSeen_idempotent(t *testing.T) {
	h := newTestHandlerDB(t)
	id := seedAnime(t, h, 201, "测试番B")

	if err := store.UpdateCurrentRemarks(h.db, id, "更新至第10集"); err != nil {
		t.Fatalf("UpdateCurrentRemarks: %v", err)
	}

	// 第一次标记
	code1, _ := callMarkSeen(t, h, id)
	if code1 != http.StatusOK {
		t.Fatalf("第一次标记状态码 = %d, 期望 200", code1)
	}

	// 第二次标记（幂等）
	code2, body2 := callMarkSeen(t, h, id)
	if code2 != http.StatusOK {
		t.Fatalf("第二次标记状态码 = %d, 期望 200", code2)
	}

	data, _ := body2["data"].(map[string]any)
	if data["has_unseen_update"] != false {
		t.Errorf("第二次标记 has_unseen_update = %v, 期望 false", data["has_unseen_update"])
	}
}

// TestListAnimes_hasUnseenUpdateField 验证列表返回 has_unseen_update 字段
func TestListAnimes_hasUnseenUpdateField(t *testing.T) {
	h := newTestHandlerDB(t)
	id := seedAnime(t, h, 202, "测试番C")

	// 设置 current_remarks 和 seen_remarks 产生差异
	if err := store.UpdateCurrentRemarks(h.db, id, "更新至第8集"); err != nil {
		t.Fatalf("UpdateCurrentRemarks: %v", err)
	}
	if err := store.MarkAnimeSeen(h.db, id, "更新至第5集", 5); err != nil {
		t.Fatalf("MarkAnimeSeen: %v", err)
	}

	// 调用 ListAnimes
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/animes", nil)
	h.ListAnimes(c)

	if w.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, 期望 200", w.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}

	data, ok := resp["data"].([]any)
	if !ok || len(data) == 0 {
		t.Fatalf("data 字段为空或不是数组")
	}

	// 找到测试动漫
	var found bool
	for _, item := range data {
		anime := item.(map[string]any)
		if anime["name"] == "测试番C" {
			found = true
			// 验证 has_unseen_update 字段存在且为 true（8 > 5）
			if anime["has_unseen_update"] != true {
				t.Errorf("has_unseen_update = %v, 期望 true (current=8集 > seen=5集)", anime["has_unseen_update"])
			}
			break
		}
	}
	if !found {
		t.Fatalf("未找到测试动漫")
	}
}

// TestListAnimes_hasUnseenUpdateFalse 验证无更新时 has_unseen_update=false
func TestListAnimes_hasUnseenUpdateFalse(t *testing.T) {
	h := newTestHandlerDB(t)
	id := seedAnime(t, h, 203, "测试番D")

	// 设置相同的 current_remarks 和 seen_remarks
	if err := store.UpdateCurrentRemarks(h.db, id, "更新至第10集"); err != nil {
		t.Fatalf("UpdateCurrentRemarks: %v", err)
	}
	if err := store.MarkAnimeSeen(h.db, id, "更新至第10集", 10); err != nil {
		t.Fatalf("MarkAnimeSeen: %v", err)
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/animes", nil)
	h.ListAnimes(c)

	var resp map[string]any
	json.Unmarshal(w.Body.Bytes(), &resp)

	data := resp["data"].([]any)
	for _, item := range data {
		anime := item.(map[string]any)
		if anime["name"] == "测试番D" {
			if anime["has_unseen_update"] != false {
				t.Errorf("has_unseen_update = %v, 期望 false (current=seen)", anime["has_unseen_update"])
			}
			return
		}
	}
	t.Fatalf("未找到测试动漫")
}
