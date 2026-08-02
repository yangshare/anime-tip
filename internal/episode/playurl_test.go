package episode

import "testing"

func TestHasEpisodeInURL(t *testing.T) {
	cases := []struct {
		name    string
		playURL string
		wantEp  int
		wantOk  bool
	}{
		// 命中：末段纯数字（带尾斜杠）
		{"末段纯数字带斜杠", "https://nmsp9.cc/play/256128-4-33/", 33, true},
		// 命中：末段纯数字（无尾斜杠）
		{"末段纯数字无斜杠", "https://nmsp9.cc/play/256128-4-33", 33, true},
		// 命中：fragment 不参与识别，但保留（这里只验识别）
		{"带fragment仍命中", "https://nmsp9.cc/play/256128-4-33#part=a", 33, true},
		// 不命中：B 番末段 ep3537934 非纯数字
		{"B番不命中", "https://www.bilibili.com/bangumi/play/ep3537934?spm_id_from=foo", 0, false},
		// 命中：末段 9 纯数字（前两段非数字也行）
		{"字母段后数字段", "https://example.com/play/abc-10-9", 9, true},
		// 不命中：末段无 "-" 多段结构（单段纯数字）
		{"单段数字不命中", "https://example.com/v/12345", 0, false},
		// 不处理：空串
		{"空串不处理", "", 0, false},
		// 不命中：非法 URL 解析失败（覆盖 url.Parse error 分支）
		{"非法URL解析失败", ":", 0, false},
		// 命中：带 query 参数，path 解析仍正常
		{"带query参数仍命中", "https://example.com/play/a-b-3?foo=bar", 3, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotEp, gotOk := HasEpisodeInURL(c.playURL)
			if gotEp != c.wantEp || gotOk != c.wantOk {
				t.Errorf("HasEpisodeInURL(%q) = (%d, %v), want (%d, %v)",
					c.playURL, gotEp, gotOk, c.wantEp, c.wantOk)
			}
		})
	}
}
