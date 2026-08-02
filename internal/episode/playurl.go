package episode

import (
	"net/url"
	"strconv"
	"strings"
)

// episodeSegment 解析 playURL 的 path 末段，返回识别/替换集数位所需的全部信息。
//
// 规则：path 末段（去尾斜杠后）按 "-" 切片，
// 仅当切片数 ≥ 3 且最末切片为纯数字时视为命中集数位。
//
// 返回：
//
//	u           = 解析后的 *url.URL（解析失败时为 nil）
//	segments    = path（去尾斜杠后）按 "/" 的切片；trimmed 为空时为 nil
//	parts       = 末段按 "-" 的切片；末段为空时为 nil
//	hasTrailing = 原 path 是否以 "/" 结尾（替换时需补回）
//	matched     = 是否命中集数识别规则
func episodeSegment(playURL string) (u *url.URL, segments []string, parts []string, hasTrailing bool, matched bool) {
	u, err := url.Parse(playURL)
	if err != nil || u == nil {
		return nil, nil, nil, false, false
	}
	path := u.Path
	hasTrailing = strings.HasSuffix(path, "/")
	trimmed := strings.TrimSuffix(path, "/")
	if trimmed == "" {
		return u, nil, nil, hasTrailing, false
	}
	segments = strings.Split(trimmed, "/")
	last := segments[len(segments)-1]
	parts = strings.Split(last, "-")
	if len(parts) < 3 {
		return u, segments, parts, hasTrailing, false
	}
	if _, err := strconv.Atoi(parts[len(parts)-1]); err != nil {
		return u, segments, parts, hasTrailing, false
	}
	return u, segments, parts, hasTrailing, true
}

// HasEpisodeInURL 返回链接中识别到的集数位。
// ok=false 表示 play_url 不符合集数识别规则或为空串。
func HasEpisodeInURL(playURL string) (ep int, ok bool) {
	_, _, parts, _, matched := episodeSegment(playURL)
	if !matched {
		return 0, false
	}
	// matched=true 时 parts 最末段必为纯数字（episodeSegment 已校验）
	n, _ := strconv.Atoi(parts[len(parts)-1])
	return n, true
}

// ReplaceEpisodeInURL 把命中的集数位替换为 newEp，保留其余 path 段与 query/fragment/host。
// 不命中（含空串）或 newEp<=0 时原样返回 playURL，不做任何改动。
func ReplaceEpisodeInURL(playURL string, newEp int) string {
	if newEp <= 0 {
		return playURL
	}
	u, segments, parts, hasTrailing, matched := episodeSegment(playURL)
	if !matched || u == nil || len(segments) == 0 {
		return playURL
	}
	parts[len(parts)-1] = strconv.Itoa(newEp)
	segments[len(segments)-1] = strings.Join(parts, "-")
	newPath := strings.Join(segments, "/")
	if hasTrailing {
		newPath += "/"
	}
	u.Path = newPath
	return u.String()
}
