package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/a2a-think-tank/backend/internal/repository"
)

const (
	PresetKeyScheduledSandboxCleaner  = "scheduled_sandbox_cleaner"
	ScheduledTaskPresetSandboxCleanup = "builtin_sandbox_cache_cleanup"
	scheduledSandboxCleanerSeededKey  = "builtin_scheduled_sandbox_cleaner_seeded_v1"
	minScheduledTaskIntervalMinutes   = 5
	maxScheduledTaskIntervalMinutes   = 10080 // 7 days
)

// CreateScheduledTaskInput defines parameters for creating a scheduled agent task.
type CreateScheduledTaskInput struct {
	Name            string                           `json:"name"`
	Description     string                           `json:"description,omitempty"`
	AgentID         string                           `json:"agent_id"`
	TaskKind        domain.ScheduledTaskKind         `json:"task_kind,omitempty"`
	Enabled         *bool                            `json:"enabled,omitempty"`
	ScheduleType    domain.ScheduledScheduleType     `json:"schedule_type,omitempty"`
	IntervalMinutes int                              `json:"interval_minutes,omitempty"`
	DailyTime       string                           `json:"daily_time,omitempty"`
	Prompt          string                           `json:"prompt,omitempty"`
	SandboxConfig   *domain.SandboxCleanupTaskConfig `json:"sandbox_config,omitempty"`
	PostToChat      *bool                            `json:"post_to_chat,omitempty"`
}

// UpdateScheduledTaskInput defines mutable fields on an existing scheduled agent task.
type UpdateScheduledTaskInput struct {
	Name            *string                          `json:"name,omitempty"`
	Description     *string                          `json:"description,omitempty"`
	AgentID         *string                          `json:"agent_id,omitempty"`
	Enabled         *bool                            `json:"enabled,omitempty"`
	ScheduleType    *domain.ScheduledScheduleType    `json:"schedule_type,omitempty"`
	IntervalMinutes *int                             `json:"interval_minutes,omitempty"`
	DailyTime       *string                          `json:"daily_time,omitempty"`
	Prompt          *string                          `json:"prompt,omitempty"`
	SandboxConfig   *domain.SandboxCleanupTaskConfig `json:"sandbox_config,omitempty"`
	PostToChat      *bool                            `json:"post_to_chat,omitempty"`
}

// EnsureSandboxCleanerResult reports the ensured built-in sandbox cleanup agent and scheduled task.
type EnsureSandboxCleanerResult struct {
	Agent        *domain.Agent              `json:"agent"`
	Task         *domain.ScheduledAgentTask `json:"task"`
	Conversation *domain.Conversation       `json:"conversation,omitempty"`
	CreatedAgent bool                       `json:"created_agent"`
	CreatedTask  bool                       `json:"created_task"`
}

// ScheduledAgentService manages recurring scheduled agents, including the built-in
// "定时清理沙箱缓存" agent that periodically inspects and safely cleans sandbox caches.
type ScheduledAgentService struct {
	repo         *repository.ScheduledAgentRepo
	settingRepo  domain.SettingRepository
	agentSvc     *AgentService
	chatSvc      *ChatService
	storageGCSvc *StorageGCService
	pub          domain.EventPublisher

	reloadCh chan struct{}
	runMu    sync.Mutex
	running  map[string]bool
	wg       sync.WaitGroup

	// loopCancel stops the scheduler loop; Shutdown cancels it and waits for in-flight runs.
	loopCancel context.CancelFunc
}

func NewScheduledAgentService(
	repo *repository.ScheduledAgentRepo,
	settingRepo domain.SettingRepository,
	agentSvc *AgentService,
	chatSvc *ChatService,
	storageGCSvc *StorageGCService,
	pub domain.EventPublisher,
) *ScheduledAgentService {
	return &ScheduledAgentService{
		repo:         repo,
		settingRepo:  settingRepo,
		agentSvc:     agentSvc,
		chatSvc:      chatSvc,
		storageGCSvc: storageGCSvc,
		pub:          pub,
		reloadCh:     make(chan struct{}, 1),
		running:      make(map[string]bool),
	}
}

// SeedDefaultSandboxCleanupAgent creates the built-in sandbox-cache cleanup scheduled agent
// once per database, respecting any later user edits or deletions.
func (s *ScheduledAgentService) SeedDefaultSandboxCleanupAgent(ctx context.Context) error {
	if s == nil || s.settingRepo == nil || s.repo == nil || s.agentSvc == nil {
		return nil
	}
	settings, err := s.settingRepo.GetAll(ctx)
	if err != nil {
		return err
	}
	if settings[scheduledSandboxCleanerSeededKey] == "true" {
		return nil
	}
	res, err := s.EnsureSandboxCleanupScheduledAgent(ctx)
	if err != nil {
		return err
	}
	if err := s.settingRepo.SetMany(ctx, map[string]string{
		scheduledSandboxCleanerSeededKey: "true",
	}); err != nil {
		return err
	}
	obs.Logger(ctx).Info("seeded built-in scheduled sandbox cleanup agent",
		"agent_id", res.Agent.ID, "task_id", res.Task.ID,
		"created_agent", res.CreatedAgent, "created_task", res.CreatedTask)
	return nil
}

// EnsureSandboxCleanupScheduledAgent idempotently ensures both the built-in "沙箱清理定时 Agent"
// and its recurring "定时清理沙箱缓存" scheduled task exist.
func (s *ScheduledAgentService) EnsureSandboxCleanupScheduledAgent(ctx context.Context) (*EnsureSandboxCleanerResult, error) {
	if s == nil || s.repo == nil || s.agentSvc == nil {
		return nil, domain.NewInternalError(errors.New("scheduled agent service not initialized"))
	}

	res := &EnsureSandboxCleanerResult{}

	// 1. Find or create the dedicated built-in sandbox cleaner agent.
	agents, err := s.agentSvc.List(ctx, nil, nil)
	if err != nil {
		return nil, err
	}
	for i := range agents {
		if agents[i].PresetKey == PresetKeyScheduledSandboxCleaner || strings.EqualFold(strings.TrimSpace(agents[i].Name), "沙箱清理定时 Agent") {
			ag := agents[i]
			res.Agent = &ag
			break
		}
	}

	if res.Agent == nil {
		hc := domain.HarnessConfig{
			Enabled:           true,
			ApprovalPolicy:    domain.HarnessApprovalAuto,
			MaxSteps:          10,
			CommandTimeoutSec: 60,
			ToolGroups:        []string{"maintenance", "filesystem"},
		}
		created, createErr := s.agentSvc.Create(ctx, CreateAgentInput{
			Type:        domain.AgentTypeHosted,
			Role:        domain.AgentRoleSpecialist,
			PresetKey:   PresetKeyScheduledSandboxCleaner,
			Name:        "沙箱清理定时 Agent",
			Avatar:      "clock.arrow.circlepath",
			Description: "定时巡检并安全清理历史 QA 沙箱目录、临时沙箱缓存、上传残片与孤儿附件，自动保护运行中的沙箱任务",
			SystemPrompt: `你是「沙箱清理定时 Agent」，负责定期巡检并安全清理本地沙箱缓存与临时存储残片。

【核心职责】
1. 按调度计划或用户指令调用 inspect_sandbox_cache 巡检 QA 沙箱目录 (qa_sandboxes)、系统临时沙箱目录以及孤儿上传残片的磁盘占用。
2. 调用 cleanup_sandbox_cache 安全清理超过保留期的历史沙箱目录与临时文件；系统会自动跳过并保护正在运行中的 QA 沙箱以及正常对话消息数据。
3. 每次巡检或清理后，用清晰简洁的中文向用户汇报清理数量、释放空间以及剩余磁盘占用。`,
			HarnessConfig: &hc,
			Skills: []domain.AgentSkillSpec{
				{
					ID:          "sandbox_cache_cleanup",
					Name:        "定时清理沙箱缓存",
					Description: "按保留策略安全清理过期 QA 沙箱目录、临时沙箱缓存与上传残片，自动保护在途沙箱",
					Tags:        []string{"scheduled", "maintenance", "sandbox", "cache", "gc"},
				},
				{
					ID:          "sandbox_cache_inspect",
					Name:        "沙箱缓存占用巡检",
					Description: "统计本地 QA 沙箱目录数量、磁盘占用及可回收缓存规模",
					Tags:        []string{"maintenance", "sandbox", "inspection"},
				},
			},
			InputModes: []string{"text/plain"},
		})
		if createErr != nil {
			return nil, createErr
		}
		res.Agent = created
		res.CreatedAgent = true
	}

	// 2. Ensure its direct conversation exists so scheduled reports can be reviewed in chat.
	var convID string
	if s.chatSvc != nil {
		if conv, convErr := s.chatSvc.GetOrCreateDirectConversation(ctx, res.Agent.ID); convErr == nil && conv != nil {
			res.Conversation = conv
			convID = conv.ID
		}
	}

	// 3. Find or create the built-in scheduled task.
	existingTask, err := s.repo.GetTaskByPresetKey(ctx, ScheduledTaskPresetSandboxCleanup)
	if err == nil && existingTask != nil {
		changed := false
		if existingTask.AgentID != res.Agent.ID {
			existingTask.AgentID = res.Agent.ID
			changed = true
		}
		if convID != "" && existingTask.ConversationID == "" {
			existingTask.ConversationID = convID
			changed = true
		}
		if changed {
			_ = s.repo.UpdateTask(ctx, existingTask)
		}
		res.Task = existingTask
		return res, nil
	}
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}

	cfg := domain.DefaultSandboxCleanupTaskConfig()
	cfgBytes, _ := json.Marshal(cfg)
	now := time.Now()
	next := computeNextRunTime(domain.ScheduledScheduleInterval, 60, "03:00", now)
	task := &domain.ScheduledAgentTask{
		ID:              domain.NewID("sched_"),
		PresetKey:       ScheduledTaskPresetSandboxCleanup,
		Name:            "定时清理沙箱缓存",
		Description:     "定期扫描并安全清理历史 QA 沙箱目录、临时沙箱缓存及上传残片，自动保护运行中的沙箱任务",
		AgentID:         res.Agent.ID,
		ConversationID:  convID,
		TaskKind:        domain.ScheduledTaskKindSandboxCleanup,
		Enabled:         true,
		ScheduleType:    domain.ScheduledScheduleInterval,
		IntervalMinutes: 60,
		DailyTime:       "03:00",
		ConfigJSON:      string(cfgBytes),
		PostToChat:      true,
		NextRunAt:       &next,
	}
	if err := s.repo.CreateTask(ctx, task); err != nil {
		return nil, err
	}
	res.Task = task
	res.CreatedTask = true
	s.notifyReload()
	return res, nil
}

func (s *ScheduledAgentService) ListTasks(ctx context.Context) ([]domain.ScheduledAgentTask, error) {
	if s == nil || s.repo == nil {
		return []domain.ScheduledAgentTask{}, nil
	}
	return s.repo.ListTasks(ctx)
}

func (s *ScheduledAgentService) GetTask(ctx context.Context, id string) (*domain.ScheduledAgentTask, error) {
	if s == nil || s.repo == nil {
		return nil, repository.ErrNotFound
	}
	return s.repo.GetTaskByID(ctx, id)
}

func (s *ScheduledAgentService) ListRuns(ctx context.Context, taskID string, limit int) ([]domain.ScheduledAgentRun, error) {
	if s == nil || s.repo == nil {
		return []domain.ScheduledAgentRun{}, nil
	}
	return s.repo.ListRuns(ctx, taskID, limit)
}

func (s *ScheduledAgentService) RunningTaskIDs() []string {
	if s == nil {
		return nil
	}
	s.runMu.Lock()
	defer s.runMu.Unlock()
	out := make([]string, 0, len(s.running))
	for id, active := range s.running {
		if active {
			out = append(out, id)
		}
	}
	return out
}

func (s *ScheduledAgentService) CreateTask(ctx context.Context, in CreateScheduledTaskInput) (*domain.ScheduledAgentTask, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, domain.NewValidationError("定时任务名称不能为空")
	}
	kind := in.TaskKind
	if kind == "" {
		kind = domain.ScheduledTaskKindSandboxCleanup
	}
	if kind != domain.ScheduledTaskKindSandboxCleanup && kind != domain.ScheduledTaskKindAgentPrompt {
		return nil, domain.NewValidationError("不支持的定时任务类型: %s", kind)
	}

	agentID := strings.TrimSpace(in.AgentID)
	if agentID != "" && s.agentSvc != nil {
		if _, err := s.agentSvc.GetByID(ctx, agentID); err != nil {
			return nil, domain.NewValidationError("关联的 Agent 不存在: %s", agentID)
		}
	} else if kind == domain.ScheduledTaskKindAgentPrompt {
		return nil, domain.NewValidationError("自定义定时任务必须选择关联 Agent")
	}

	if kind == domain.ScheduledTaskKindAgentPrompt && strings.TrimSpace(in.Prompt) == "" {
		return nil, domain.NewValidationError("定时对话任务必须填写执行指令 (prompt)")
	}

	scheduleType := in.ScheduleType
	if scheduleType == "" {
		scheduleType = domain.ScheduledScheduleInterval
	}
	intervalMins := in.IntervalMinutes
	if intervalMins == 0 {
		intervalMins = 60
	}
	dailyTime := strings.TrimSpace(in.DailyTime)
	if dailyTime == "" {
		dailyTime = "03:00"
	}
	if err := validateSchedule(scheduleType, intervalMins, dailyTime); err != nil {
		return nil, err
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	postToChat := true
	if in.PostToChat != nil {
		postToChat = *in.PostToChat
	}

	var convID string
	if agentID != "" && s.chatSvc != nil {
		if conv, err := s.chatSvc.GetOrCreateDirectConversation(ctx, agentID); err == nil && conv != nil {
			convID = conv.ID
		}
	}

	cfgJSON := ""
	if kind == domain.ScheduledTaskKindSandboxCleanup {
		cfg := domain.DefaultSandboxCleanupTaskConfig()
		if in.SandboxConfig != nil {
			cfg = in.SandboxConfig.Normalize()
		}
		b, _ := json.Marshal(cfg)
		cfgJSON = string(b)
	}

	var nextRun *time.Time
	if enabled {
		n := computeNextRunTime(scheduleType, intervalMins, dailyTime, time.Now())
		nextRun = &n
	}

	task := &domain.ScheduledAgentTask{
		ID:              domain.NewID("sched_"),
		Name:            name,
		Description:     strings.TrimSpace(in.Description),
		AgentID:         agentID,
		ConversationID:  convID,
		TaskKind:        kind,
		Enabled:         enabled,
		ScheduleType:    scheduleType,
		IntervalMinutes: intervalMins,
		DailyTime:       dailyTime,
		Prompt:          strings.TrimSpace(in.Prompt),
		ConfigJSON:      cfgJSON,
		PostToChat:      postToChat,
		NextRunAt:       nextRun,
	}
	if err := s.repo.CreateTask(ctx, task); err != nil {
		return nil, err
	}
	s.notifyReload()
	return task, nil
}

func (s *ScheduledAgentService) UpdateTask(ctx context.Context, id string, in UpdateScheduledTaskInput) (*domain.ScheduledAgentTask, error) {
	task, err := s.repo.GetTaskByID(ctx, id)
	if err != nil {
		return nil, err
	}

	scheduleChanged := false
	if in.Name != nil {
		trimmed := strings.TrimSpace(*in.Name)
		if trimmed == "" {
			return nil, domain.NewValidationError("定时任务名称不能为空")
		}
		task.Name = trimmed
	}
	if in.Description != nil {
		task.Description = strings.TrimSpace(*in.Description)
	}
	if in.AgentID != nil {
		aid := strings.TrimSpace(*in.AgentID)
		if aid != "" && s.agentSvc != nil {
			if _, err := s.agentSvc.GetByID(ctx, aid); err != nil {
				return nil, domain.NewValidationError("关联的 Agent 不存在: %s", aid)
			}
			task.AgentID = aid
			if s.chatSvc != nil {
				if conv, convErr := s.chatSvc.GetOrCreateDirectConversation(ctx, aid); convErr == nil && conv != nil {
					task.ConversationID = conv.ID
				}
			}
		}
	}
	if in.ScheduleType != nil {
		task.ScheduleType = *in.ScheduleType
		scheduleChanged = true
	}
	if in.IntervalMinutes != nil {
		task.IntervalMinutes = *in.IntervalMinutes
		scheduleChanged = true
	}
	if in.DailyTime != nil {
		task.DailyTime = strings.TrimSpace(*in.DailyTime)
		scheduleChanged = true
	}
	if err := validateSchedule(task.ScheduleType, task.IntervalMinutes, task.DailyTime); err != nil {
		return nil, err
	}
	if in.Prompt != nil {
		task.Prompt = strings.TrimSpace(*in.Prompt)
	}
	if task.TaskKind == domain.ScheduledTaskKindAgentPrompt && task.Prompt == "" {
		return nil, domain.NewValidationError("定时对话任务必须填写执行指令 (prompt)")
	}
	if in.SandboxConfig != nil && task.TaskKind == domain.ScheduledTaskKindSandboxCleanup {
		cfg := in.SandboxConfig.Normalize()
		b, _ := json.Marshal(cfg)
		task.ConfigJSON = string(b)
	}
	if in.PostToChat != nil {
		task.PostToChat = *in.PostToChat
	}
	if in.Enabled != nil && task.Enabled != *in.Enabled {
		task.Enabled = *in.Enabled
		scheduleChanged = true
	}

	if !task.Enabled {
		task.NextRunAt = nil
	} else if scheduleChanged || task.NextRunAt == nil {
		next := computeNextRunTime(task.ScheduleType, task.IntervalMinutes, task.DailyTime, time.Now())
		task.NextRunAt = &next
	}

	if err := s.repo.UpdateTask(ctx, task); err != nil {
		return nil, err
	}
	s.notifyReload()
	return task, nil
}

func (s *ScheduledAgentService) DeleteTask(ctx context.Context, id string) error {
	if err := s.repo.DeleteTask(ctx, id); err != nil {
		return err
	}
	s.notifyReload()
	return nil
}

// RunTaskNow executes a scheduled agent task immediately (trigger="manual").
func (s *ScheduledAgentService) RunTaskNow(ctx context.Context, taskID string) (*domain.ScheduledAgentTask, *domain.ScheduledAgentRun, error) {
	task, err := s.repo.GetTaskByID(ctx, taskID)
	if err != nil {
		return nil, nil, err
	}
	return s.executeTask(ctx, task, "manual")
}

// Shutdown stops the scheduler loop and waits for all in-flight scheduled runs to finish or
// for ctx to expire, whichever comes first.
func (s *ScheduledAgentService) Shutdown(ctx context.Context) {
	if s == nil {
		return
	}
	s.runMu.Lock()
	cancel := s.loopCancel
	s.runMu.Unlock()
	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// scheduledRetryBackoff paces re-evaluation when a due task is still running elsewhere so the
// scheduler loop pauses instead of spinning at zero delay.
const scheduledRetryBackoff = 2 * time.Second

func (s *ScheduledAgentService) isTaskRunning(id string) bool {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	return s.running[id]
}

// StartLoop runs the dynamic background scheduler for all enabled ScheduledAgentTasks.
func (s *ScheduledAgentService) StartLoop(ctx context.Context) <-chan struct{} {
	loopCtx, cancel := context.WithCancel(ctx)
	s.runMu.Lock()
	s.loopCancel = cancel
	s.runMu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()

		if recovered, err := s.repo.RecoverStaleRunning(context.Background()); err != nil {
			slog.Warn("scheduled agent: recover stale runs failed", "error", err)
		} else if recovered > 0 {
			slog.Info("scheduled agent: recovered stale runs on startup", "count", recovered)
		}

		for {
			if loopCtx.Err() != nil {
				return
			}

			tasks, err := s.repo.ListTasks(context.Background())
			if err != nil {
				slog.Warn("scheduled agent: list tasks failed", "error", err)
				timer := time.NewTimer(30 * time.Second)
				select {
				case <-loopCtx.Done():
					timer.Stop()
					return
				case <-s.reloadCh:
					timer.Stop()
					continue
				case <-timer.C:
					continue
				}
			}

			now := time.Now()
			var nextWake *time.Time
			var dueTasks []domain.ScheduledAgentTask

			for i := range tasks {
				t := tasks[i]
				if !t.Enabled {
					continue
				}
				if t.NextRunAt == nil {
					next := computeNextRunTime(t.ScheduleType, t.IntervalMinutes, t.DailyTime, now)
					t.NextRunAt = &next
					_ = s.repo.UpdateTask(context.Background(), &t)
				}
				if !t.NextRunAt.After(now) {
					dueTasks = append(dueTasks, t)
					continue
				}
				if nextWake == nil || t.NextRunAt.Before(*nextWake) {
					cp := *t.NextRunAt
					nextWake = &cp
				}
			}

			if len(dueTasks) > 0 {
				for i := range dueTasks {
					if loopCtx.Err() != nil {
						return
					}
					t := dueTasks[i]
					// A manual run may already hold this task; skip it and re-evaluate after a short
					// backoff instead of busy-looping on the still-due NextRunAt.
					if s.isTaskRunning(t.ID) {
						backoff := time.Now().Add(scheduledRetryBackoff)
						if nextWake == nil || backoff.Before(*nextWake) {
							nextWake = &backoff
						}
						continue
					}
					if _, _, execErr := s.executeTask(ctx, &t, "scheduled"); execErr != nil && loopCtx.Err() == nil {
						slog.Warn("scheduled agent execution failed", "task_id", t.ID, "name", t.Name, "error", execErr)
					}
				}
				if nextWake == nil || !nextWake.After(time.Now()) {
					// All due tasks executed and advanced NextRunAt; avoid an immediate re-poll.
					backoff := time.Now().Add(scheduledRetryBackoff)
					nextWake = &backoff
				}
			}

			if nextWake == nil {
				select {
				case <-loopCtx.Done():
					return
				case <-s.reloadCh:
					continue
				}
			}

			waitDur := time.Until(*nextWake)
			if waitDur < 250*time.Millisecond {
				waitDur = 250 * time.Millisecond
			}
			// Cap sleep interval at 5 minutes so system sleep/wake clock jumps are detected promptly.
			if waitDur > 5*time.Minute {
				waitDur = 5 * time.Minute
			}

			timer := time.NewTimer(waitDur)
			select {
			case <-loopCtx.Done():
				timer.Stop()
				return
			case <-s.reloadCh:
				timer.Stop()
				continue
			case <-timer.C:
			}
		}
	}()
	return done
}

func (s *ScheduledAgentService) executeTask(
	ctx context.Context,
	task *domain.ScheduledAgentTask,
	trigger string,
) (*domain.ScheduledAgentTask, *domain.ScheduledAgentRun, error) {
	if task == nil {
		return nil, nil, domain.NewValidationError("定时任务不能为空")
	}

	s.runMu.Lock()
	if s.running[task.ID] {
		s.runMu.Unlock()
		return nil, nil, domain.NewValidationError("该定时任务正在执行中，请稍候")
	}
	s.running[task.ID] = true
	s.wg.Add(1)
	s.runMu.Unlock()

	defer func() {
		s.runMu.Lock()
		delete(s.running, task.ID)
		s.runMu.Unlock()
		s.wg.Done()
	}()

	startedAt := time.Now()
	run := &domain.ScheduledAgentRun{
		ID:             domain.NewID("srun_"),
		TaskID:         task.ID,
		AgentID:        task.AgentID,
		ConversationID: task.ConversationID,
		Trigger:        trigger,
		Status:         "running",
		StartedAt:      startedAt,
	}
	if err := s.repo.CreateRun(context.Background(), run); err != nil {
		return nil, nil, err
	}

	var (
		summary      string
		detailMap    map[string]any
		bytesFreed   int64
		itemsRemoved int
		execErr      error
		reportMD     string
	)

	switch task.TaskKind {
	case domain.ScheduledTaskKindSandboxCleanup:
		summary, detailMap, bytesFreed, itemsRemoved, reportMD, execErr = s.runSandboxCleanupTask(ctx, task, trigger)
	case domain.ScheduledTaskKindAgentPrompt:
		summary, detailMap, execErr = s.runPromptTask(ctx, task)
	default:
		execErr = domain.NewValidationError("不支持的任务类型: %s", task.TaskKind)
	}

	finishedAt := time.Now()
	run.FinishedAt = &finishedAt
	run.DurationMS = finishedAt.Sub(startedAt).Milliseconds()
	run.BytesFreed = bytesFreed
	run.ItemsRemoved = itemsRemoved
	run.Summary = summary
	if len(detailMap) > 0 {
		if b, err := json.Marshal(detailMap); err == nil {
			run.DetailJSON = string(b)
		}
	}
	if execErr != nil {
		run.Status = "failed"
		run.ErrorMessage = execErr.Error()
		if run.Summary == "" {
			run.Summary = "执行失败：" + execErr.Error()
		}
	} else {
		run.Status = "completed"
	}
	_ = s.repo.UpdateRun(context.Background(), run)

	// Refresh latest persisted task fields before writing back run stats so concurrent edits aren't lost.
	freshTask, getErr := s.repo.GetTaskByID(context.Background(), task.ID)
	if getErr != nil || freshTask == nil {
		freshTask = task
	}
	freshTask.LastRunAt = &finishedAt
	freshTask.LastStatus = run.Status
	freshTask.LastSummary = run.Summary
	freshTask.LastError = run.ErrorMessage
	freshTask.LastBytesFreed = bytesFreed
	freshTask.TotalRuns++
	freshTask.TotalBytesFreed += bytesFreed
	if freshTask.Enabled {
		next := computeNextRunTime(freshTask.ScheduleType, freshTask.IntervalMinutes, freshTask.DailyTime, finishedAt)
		freshTask.NextRunAt = &next
	} else {
		freshTask.NextRunAt = nil
	}
	_ = s.repo.UpdateTask(context.Background(), freshTask)

	// Optionally post a concise report message into the scheduled agent's conversation.
	var postedMsg *domain.Message
	shouldPost := freshTask.PostToChat &&
		freshTask.TaskKind == domain.ScheduledTaskKindSandboxCleanup &&
		reportMD != "" &&
		freshTask.AgentID != "" &&
		s.chatSvc != nil &&
		(trigger == "manual" || itemsRemoved > 0 || bytesFreed > 0 || freshTask.TotalRuns == 1)

	if shouldPost {
		convID := strings.TrimSpace(freshTask.ConversationID)
		if convID == "" {
			if conv, convErr := s.chatSvc.GetOrCreateDirectConversation(context.Background(), freshTask.AgentID); convErr == nil && conv != nil {
				convID = conv.ID
				freshTask.ConversationID = convID
				_ = s.repo.UpdateTask(context.Background(), freshTask)
			}
		}
		if convID != "" {
			if msg, postErr := s.chatSvc.PostScheduledAgentMessage(context.Background(), convID, freshTask.AgentID, reportMD); postErr == nil {
				postedMsg = msg
			}
		}
	}

	if s.pub != nil {
		payload := map[string]any{
			"task": freshTask,
			"run":  run,
		}
		if postedMsg != nil {
			payload["message"] = postedMsg
		}
		s.pub.Publish(freshTask.ConversationID, domain.StreamEnvelope{
			Event:          "scheduler.run_completed",
			ConversationID: freshTask.ConversationID,
			AgentID:        freshTask.AgentID,
			Data:           payload,
		})
	}

	return freshTask, run, execErr
}

func (s *ScheduledAgentService) runSandboxCleanupTask(
	ctx context.Context,
	task *domain.ScheduledAgentTask,
	trigger string,
) (summary string, detail map[string]any, bytesFreed int64, itemsRemoved int, reportMD string, err error) {
	if s.storageGCSvc == nil {
		return "", nil, 0, 0, "", domain.NewInternalError(errors.New("storage gc service not initialized"))
	}
	cfg := parseSandboxCleanupConfig(task.ConfigJSON)
	beforeUsage := s.storageGCSvc.InspectUsage(ctx)
	activeProtected := s.storageGCSvc.ActiveSandboxCount()

	gcTrigger := "scheduled_agent"
	if trigger == "manual" {
		gcTrigger = "scheduled_agent_manual"
	}
	stats, afterUsage, runErr := s.storageGCSvc.RunSandboxCacheCleanup(ctx, gcTrigger, cfg)
	if runErr != nil {
		return "", nil, 0, 0, "", runErr
	}

	itemsRemoved = stats.SandboxDirsRemoved + stats.OrphanTempFilesRemoved + stats.UnboundAttachments + stats.DeletedConvAttachments + stats.EmptyDirsRemoved
	bytesFreed = stats.BytesFreed

	var parts []string
	if stats.SandboxDirsRemoved > 0 {
		parts = append(parts, fmt.Sprintf("沙箱目录 %d 个", stats.SandboxDirsRemoved))
	}
	if stats.OrphanTempFilesRemoved > 0 {
		parts = append(parts, fmt.Sprintf("临时残片 %d 个", stats.OrphanTempFilesRemoved))
	}
	if stats.UnboundAttachments > 0 {
		parts = append(parts, fmt.Sprintf("未绑定附件 %d 个", stats.UnboundAttachments))
	}
	if stats.DeletedConvAttachments > 0 {
		parts = append(parts, fmt.Sprintf("已删会话附件 %d 个", stats.DeletedConvAttachments))
	}
	if stats.EmptyDirsRemoved > 0 {
		parts = append(parts, fmt.Sprintf("空目录 %d 个", stats.EmptyDirsRemoved))
	}

	if len(parts) == 0 {
		summary = fmt.Sprintf("巡检完成：暂无超期沙箱缓存需清理（当前沙箱 %d 个，占用 %s）", afterUsage.SandboxDirCount, formatBytesHuman(afterUsage.SandboxesBytes))
	} else {
		summary = fmt.Sprintf("已清理 %s，释放 %s（剩余沙箱 %d 个）", strings.Join(parts, "、"), formatBytesHuman(bytesFreed), afterUsage.SandboxDirCount)
	}

	triggerLabel := "定时巡检"
	if trigger == "manual" {
		triggerLabel = "手动触发"
	}
	policyDesc := fmt.Sprintf("保留 %d 小时内的沙箱", cfg.SandboxMaxAgeHours)
	if cfg.ForceAll || cfg.SandboxMaxAgeHours == 0 {
		policyDesc = "强制清理全部非运行中沙箱"
	}

	var md strings.Builder
	md.WriteString(fmt.Sprintf("### 🧹 %s（%s）\n\n", task.Name, triggerLabel))
	md.WriteString(fmt.Sprintf("- **清理结论**：%s\n", summary))
	md.WriteString(fmt.Sprintf("- **执行策略**：%s\n", policyDesc))
	md.WriteString(fmt.Sprintf("- **沙箱变化**：%d 个（%s）→ %d 个（%s）\n",
		beforeUsage.SandboxDirCount, formatBytesHuman(beforeUsage.SandboxesBytes),
		afterUsage.SandboxDirCount, formatBytesHuman(afterUsage.SandboxesBytes)))
	md.WriteString(fmt.Sprintf("- **累计释放空间**：%s（耗时 %dms）\n", formatBytesHuman(bytesFreed), stats.DurationMS))
	if activeProtected > 0 {
		md.WriteString(fmt.Sprintf("- **安全保护**：已自动跳过 %d 个正在运行中的 QA 沙箱目录\n", activeProtected))
	}

	detail = map[string]any{
		"stats":            stats,
		"before_usage":     beforeUsage,
		"after_usage":      afterUsage,
		"active_protected": activeProtected,
		"config":           cfg,
	}
	return summary, detail, bytesFreed, itemsRemoved, md.String(), nil
}

func (s *ScheduledAgentService) runPromptTask(ctx context.Context, task *domain.ScheduledAgentTask) (string, map[string]any, error) {
	if s.chatSvc == nil {
		return "", nil, domain.NewInternalError(errors.New("chat service not initialized"))
	}
	convID := strings.TrimSpace(task.ConversationID)
	if convID == "" {
		conv, err := s.chatSvc.GetOrCreateDirectConversation(ctx, task.AgentID)
		if err != nil {
			return "", nil, err
		}
		convID = conv.ID
		task.ConversationID = convID
	}
	res, err := s.chatSvc.SendMessage(ctx, convID, task.Prompt, nil, nil)
	if err != nil {
		return "", nil, err
	}
	summary := fmt.Sprintf("已触发 Agent 执行定时指令（消息 %s）", res.UserMessage.ID)
	return summary, map[string]any{
		"conversation_id": convID,
		"user_message_id": res.UserMessage.ID,
	}, nil
}

func (s *ScheduledAgentService) notifyReload() {
	if s == nil {
		return
	}
	select {
	case s.reloadCh <- struct{}{}:
	default:
	}
}

func parseSandboxCleanupConfig(raw string) domain.SandboxCleanupTaskConfig {
	cfg := domain.DefaultSandboxCleanupTaskConfig()
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	return cfg.Normalize()
}

func validateSchedule(scheduleType domain.ScheduledScheduleType, intervalMinutes int, dailyTime string) error {
	switch scheduleType {
	case domain.ScheduledScheduleInterval:
		if intervalMinutes < minScheduledTaskIntervalMinutes || intervalMinutes > maxScheduledTaskIntervalMinutes {
			return domain.NewValidationError("定时执行间隔必须在 %d 至 %d 分钟之间", minScheduledTaskIntervalMinutes, maxScheduledTaskIntervalMinutes)
		}
	case domain.ScheduledScheduleDaily:
		if _, _, err := parseDailyHHMM(dailyTime); err != nil {
			return domain.NewValidationError("每日定时格式无效，请使用 HH:MM（例如 03:00）")
		}
	default:
		return domain.NewValidationError("不支持的调度类型: %s", scheduleType)
	}
	return nil
}

func parseDailyHHMM(raw string) (int, int, error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return 0, 0, errors.New("invalid HH:MM")
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, errors.New("out of range")
	}
	return h, m, nil
}

func computeNextRunTime(scheduleType domain.ScheduledScheduleType, intervalMinutes int, dailyTime string, from time.Time) time.Time {
	if scheduleType == domain.ScheduledScheduleDaily {
		h, m, err := parseDailyHHMM(dailyTime)
		if err == nil {
			loc := from.Location()
			candidate := time.Date(from.Year(), from.Month(), from.Day(), h, m, 0, 0, loc)
			if !candidate.After(from) {
				candidate = candidate.AddDate(0, 0, 1)
			}
			return candidate
		}
	}
	if intervalMinutes < minScheduledTaskIntervalMinutes {
		intervalMinutes = 60
	}
	return from.Add(time.Duration(intervalMinutes) * time.Minute)
}

func formatBytesHuman(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

// sandboxCleanerBridge implements harness.SandboxCleaner backed by StorageGCService.
type sandboxCleanerBridge struct {
	gcSvc *StorageGCService
}

// NewSandboxCleanerBridge exposes StorageGCService to harness maintenance tools.
func NewSandboxCleanerBridge(gcSvc *StorageGCService) harness.SandboxCleaner {
	if gcSvc == nil {
		return nil
	}
	return &sandboxCleanerBridge{gcSvc: gcSvc}
}

func (b *sandboxCleanerBridge) InspectSandboxCache(ctx context.Context) (harness.SandboxCleanupResult, error) {
	usage := b.gcSvc.InspectUsage(ctx)
	activeProtected := b.gcSvc.ActiveSandboxCount()
	summary := fmt.Sprintf("当前共有 %d 个历史沙箱目录（占用 %s），孤儿临时文件 %d 个，未绑定附件 %d 个（受保护在途沙箱 %d 个）",
		usage.SandboxDirCount, formatBytesHuman(usage.SandboxesBytes), usage.OrphanTempFileCount, usage.UnboundAttachmentCount, activeProtected)
	return harness.SandboxCleanupResult{
		Summary: summary,
		Data: map[string]any{
			"usage":            usage,
			"active_protected": activeProtected,
		},
	}, nil
}

func (b *sandboxCleanerBridge) CleanSandboxCache(
	ctx context.Context,
	maxAgeHours int,
	forceAll bool,
	includeOrphanTemp bool,
	includeUnboundAttachments bool,
) (harness.SandboxCleanupResult, error) {
	cfg := domain.SandboxCleanupTaskConfig{
		SandboxMaxAgeHours:          maxAgeHours,
		CleanTempSandboxes:          true,
		CleanOrphanTempFiles:        includeOrphanTemp,
		CleanUnboundAttachments:     includeUnboundAttachments,
		CleanDeletedConvAttachments: includeUnboundAttachments,
		UnboundAttachmentMaxAgeHrs:  24,
		ForceAll:                    forceAll,
	}
	stats, usage, err := b.gcSvc.RunSandboxCacheCleanup(ctx, "agent_tool", cfg)
	if err != nil {
		return harness.SandboxCleanupResult{}, err
	}
	summary := fmt.Sprintf("沙箱缓存清理完成：移除沙箱目录 %d 个、临时残片 %d 个、空目录 %d 个，共释放 %s（剩余沙箱 %d 个）",
		stats.SandboxDirsRemoved, stats.OrphanTempFilesRemoved, stats.EmptyDirsRemoved, formatBytesHuman(stats.BytesFreed), usage.SandboxDirCount)
	return harness.SandboxCleanupResult{
		Summary: summary,
		Data: map[string]any{
			"stats": stats,
			"usage": usage,
		},
	}, nil
}
