package scheduler

import "testing"

func TestHasUnseenUpdate(t *testing.T) {
	cases := []struct {
		name        string
		latest      string
		seenRemarks string
		seenEpisode int
		want        bool
	}{
		// 集数前进 → 未查看
		{"集数前进", "更新至第13集", "更新至第12集", 12, true},
		// 集数相等 → 已查看
		{"集数相等", "更新至第12集", "第12集", 12, false},
		// 集数回退 → 已查看（异常情况，但不算未查看）
		{"集数回退", "更新至第11集", "更新至第12集", 12, false},
		// 解析不出、字符串变化 → 未查看
		{"变完结", "完结", "更新至第12集", 12, true},
		// 解析不出、字符串不变 → 已查看
		{"完结不变", "完结", "完结", 12, false},
		// 首次（seen 空、latest 非空）→ 未查看
		{"首次查看数字", "更新至第5集", "", 0, true},
		{"首次查看完结", "完结", "", 0, true},
		// latest 和 seen 都为空 → 已查看（无内容）
		{"都为空", "", "", 0, false},
		// 完结后回到数字集数且前进 → 未查看
		{"完结后更新", "更新至第13集", "完结", 12, true},
		// 纯数字写法前进 → 未查看
		{"纯数字前进", "13", "12", 12, true},
		// 写法变但集数相等 → 已查看
		{"写法变集数等", "第12话", "更新至12集", 12, false},
		// 基线集数缺失（关注时历史写入/完结标记）但 remarks 有值 → 退化为字符串比较，变化即未查看
		{"基线集数缺失集数前进", "更新至第12集", "更新至第11集", 0, true},
		{"基线集数缺失完结后更新", "更新至第13集", "完结", 0, true},
		// 基线集数缺失、字符串也不变 → 已查看
		{"基线集数缺失无变化", "更新至第11集", "更新至第11集", 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := HasUnseenUpdate(c.latest, c.seenRemarks, c.seenEpisode)
			if got != c.want {
				t.Errorf("HasUnseenUpdate(%q, %q, %d) = %v, want %v",
					c.latest, c.seenRemarks, c.seenEpisode, got, c.want)
			}
		})
	}
}
