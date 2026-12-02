package scheduler

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/user/anime-tip/internal/crawler"
	"github.com/user/anime-tip/internal/episode"
	"github.com/user/anime-tip/internal/notify"
	"github.com/user/anime-tip/internal/store"
)

// ErrCheckInProgress 已有检查在执行中（定时/手动撞锁或连点）。
// 属于"跳过本轮"，不是检查失败：定时路径不得因此推送失败提醒，
// 手动路径应以冲突（409）而非失败（500）响应。
var ErrCheckInProgress = errors.New("检查任务正在执行中，请稍后再试")

// checkFailureNotifier 定时检查失败时的提醒渠道抽象，便于测试注入替身。
type checkFailureNotifier interface {
	SendCheckFailure(error) error
}

type Scheduler struct {
	db              *sql.DB
	crawler         *crawler.Client
	cron            *cron.Cron
	mu              sync.Mutex
	lastCheckFailed atomic.Bool // 连续失败去重：仅失败首轮推送提醒，恢复正常后复位
	newNotifier     func(sendKey string) checkFailureNotifier
}

func New(db *sql.DB, crawler *crawler.Client) *Scheduler {
	return &Scheduler{
		db:          db,
		crawler:     crawler,
		cron:        cron.New(),
		newNotifier: func(sendKey string) checkFailureNotifier { return notify.NewServerChan(sendKey) },
	}
}

func (s *Scheduler) Start(cronExpr string) {
	s.cron.AddFunc(cronExpr, s.runScheduledCheck)
	s.cron.Start()
	log.Printf("[scheduler] 定时任务已启动: %s", cronExpr)
}

// runScheduledCheck 定时检查入口：失败时经 Server 酱推送提醒。
// 没有页面可看的定时任务，失败必须主动找得到人。
func (s *Scheduler) runScheduledCheck() {
	log.Println("[scheduler] 开始检查动漫更新...")
	if err := s.CheckUpdates(); err != nil {
		if errors.Is(err, ErrCheckInProgress) {
			// 撞锁是"本轮被跳过"，不是故障，推送假警报只会误导
			log.Println("[scheduler] 已有检查在执行中，本轮跳过")
			return
		}
		log.Printf("[scheduler] 检查更新失败: %v", err)
		s.notifyCheckFailure(err)
	}
	// 成功复位统一放在 CheckUpdates 内（手动成功也算恢复）
}

// notifyCheckFailure 推送检查失败提醒。连续失败仅首轮推送（lastCheckFailed
// 去重），推送本身失败则不置位，下轮检查失败时重试。
func (s *Scheduler) notifyCheckFailure(checkErr error) {
	if s.lastCheckFailed.Load() {
		return
	}
	sendKey, _ := store.GetSetting(s.db, "server_chan_key")
	if sendKey == "" {
		// 未配置提醒渠道：不发起注定失败的推送，也不置位——
		// 配好 key 后下一次失败仍应提醒
		log.Println("[scheduler] 未配置 Server酱 SendKey，跳过检查失败提醒")
		return
	}
	if err := s.newNotifier(sendKey).SendCheckFailure(checkErr); err != nil {
		log.Printf("[scheduler] 检查失败提醒推送失败（下轮重试）: %v", err)
		return
	}
	log.Printf("[scheduler] 已推送检查失败提醒")
	s.lastCheckFailed.Store(true)
}

func (s *Scheduler) Stop() {
	s.cron.Stop()
}

// CheckUpdates 检查所有关注动漫的更新，推送变化
func (s *Scheduler) CheckUpdates() error {
	// 防止并发执行（手动触发 + 定时触发叠加、多次点击）
	if !s.mu.TryLock() {
		return ErrCheckInProgress
	}
	defer s.mu.Unlock()

	start := time.Now()
	defer func() {
		log.Printf("[scheduler] 检查结束，耗时 %s", time.Since(start))
	}()

	animes, err := store.ListAnimes(s.db)
	if err != nil {
		return err
	}
	log.Printf("[scheduler] 开始检查动漫更新，共 %d 部", len(animes))
	if len(animes) == 0 {
		// 无事可查视作成功：若上一轮失败已推送，这里复位避免吞掉下次故障提醒
		s.lastCheckFailed.Store(false)
		log.Println("[scheduler] 关注列表为空，跳过检查")
		return nil
	}

	var updates []notify.UpdateItem
	var toUpdateBaseline []struct {
		id          int64
		lastRemarks string
		lastEpisode int
	}

	// 数据源整轮不可达检测：全部番获取失败时返回错误，让定时路径能推送
	// 提醒、手动路径能在页面看到失败（部分失败仍逐番跳过，不算整轮失败）。
	fetchFailed := 0

	for _, a := range animes {
		detail, err := s.crawler.GetAnimeDetail(a.VodID)
		if err != nil {
			log.Printf("[scheduler] 获取动漫 %s (vod_id=%d) 详情失败: %v", a.Name, a.VodID, err)
			fetchFailed++
			continue
		}

		latestRemarks := detail.VodRemarks
		shouldNotify, newRemarks, newEpisode := DecideUpdate(latestRemarks, a.LastNotifiedRemarks, a.LastNotifiedEpisode)

		// 抓到新值即写 current_remarks（与推送解耦）
		if latestRemarks != a.CurrentRemarks {
			if err := store.UpdateCurrentRemarks(s.db, a.ID, latestRemarks); err != nil {
				log.Printf("[scheduler] 更新动漫 current_remarks 失败 (id=%d): %v", a.ID, err)
			}
		}

		// 自动更新 play_url 集数位（与推送/基线解耦）：
		// 仅非首次关注（LastNotifiedRemarks != ""）才尝试，避免误动用户刚填的链接。
		if a.LastNotifiedRemarks != "" {
			if oldEp, ok := episode.HasEpisodeInURL(a.PlayURL); ok {
				if newEp, pOk := episode.ParseEpisode(latestRemarks); pOk && newEp > 0 && newEp != oldEp {
					newURL := episode.ReplaceEpisodeInURL(a.PlayURL, newEp)
					if err := store.UpdateAnimePlayURL(s.db, a.ID, newURL); err != nil {
						log.Printf("[scheduler] 更新动漫 play_url 失败 (id=%d): %v", a.ID, err)
					}
				}
			}
		}

		if shouldNotify {
			updates = append(updates, notify.UpdateItem{
				Name:      a.Name,
				Remarks:   latestRemarks,
				DetailURL: s.crawler.DetailURL(a.VodID),
			})
		}

		// 仅当基线有变化时才收集更新（避免无谓写库）
		if newRemarks != a.LastNotifiedRemarks || newEpisode != a.LastNotifiedEpisode {
			toUpdateBaseline = append(toUpdateBaseline, struct {
				id          int64
				lastRemarks string
				lastEpisode int
			}{a.ID, newRemarks, newEpisode})
		}
	}

	// 全部番获取失败：本轮等于没查，显式报错（空列表 / 部分失败不算）
	if len(animes) > 0 && fetchFailed == len(animes) {
		return fmt.Errorf("数据源不可达：本轮 %d 部番的详情获取全部失败，检查未执行", len(animes))
	}

	// 如果有更新，推送通知
	if len(updates) > 0 {
		names := make([]string, 0, len(updates))
		for _, u := range updates {
			names = append(names, "《"+u.Name+"》")
		}
		log.Printf("[scheduler] 发现 %d 部有更新：%s", len(updates), strings.Join(names, " "))

		sendKey, _ := store.GetSetting(s.db, "server_chan_key")
		sc := notify.NewServerChan(sendKey)
		if err := sc.Send(updates); err != nil {
			log.Printf("[scheduler] 推送通知失败: %v", err)
			return err
		}
		log.Printf("[scheduler] 推送了 %d 条动漫更新", len(updates))
	}

	// 推送成功后更新通知基线
	for _, u := range toUpdateBaseline {
		if err := store.UpdateNotifiedBaseline(s.db, u.id, u.lastRemarks, u.lastEpisode); err != nil {
			log.Printf("[scheduler] 更新动漫通知基线失败 (id=%d): %v", u.id, err)
		}
	}

	// 检查成功即复位失败标志（含手动触发）：手动成功也算数据源恢复，
	// 否则「失败→恢复→手动成功→再次失败」时下一轮提醒会被旧标志吞掉。
	s.lastCheckFailed.Store(false)

	return nil
}
