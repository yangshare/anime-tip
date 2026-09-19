package scheduler

import "github.com/user/anime-tip/internal/episode"

// HasUnseenUpdate 判定用户是否有未查看的更新。
//   latest       = 当前抓到的 vod_remarks（源站当前状态）
//   seenRemarks  = 库中 seen_remarks（用户已查看基线）
//   seenEpisode  = 库中 seen_episode（用户已查看时解析出的集数）
// 返回：
//   true  = 有未查看更新（高亮显示）
//   false = 已查看或无变化
//
// 判定规则：
//   - 能解析集数：仅当 latestEp > seenEpisode（严格前进）才算未查看。
//   - 基线集数缺失（seenEpisode==0 且非首次，如关注时未解析/完结标记）：
//     退化为字符串比较，latest != seenRemarks 即未查看，避免漏标。
//   - 不能解析集数：退化为字符串比较，latest != seenRemarks 即未查看。
//   - 首次（seen 为空但 latest 非空）：算未查看。
func HasUnseenUpdate(latest, seenRemarks string, seenEpisode int) bool {
	latestEp, ok := episode.ParseEpisode(latest)
	firstTime := seenRemarks == "" && seenEpisode == 0

	// 首次：如果 latest 非空则算未查看
	if firstTime {
		return latest != ""
	}

	if ok {
		// 情况 A：能解析集数，严格单调递增才算未查看
		if seenEpisode > 0 && latestEp > seenEpisode {
			return true
		}
		// 基线集数缺失但 remarks 有值：退化为字符串比较，避免漏标
		if seenEpisode == 0 {
			return latest != seenRemarks
		}
		// 相等 / 回退：算已查看
		return false
	}

	// 情况 B：解析不出集数，退化为字符串比较
	return latest != seenRemarks
}
