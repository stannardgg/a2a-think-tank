package hosted

import (
	"container/list"
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/a2aproject/a2a-go/a2a"
	"github.com/a2aproject/a2a-go/a2asrv"
)

const (
	// hostedTaskStoreMaxEntries bounds the number of in-memory hosted task snapshots.
	hostedTaskStoreMaxEntries = 256
	// hostedTaskStoreTTL is the idle time after which an unused task snapshot is evicted.
	// Exceeds DefaultAgentWaitTimeout (2h) so long-running tasks are never evicted mid-flight.
	hostedTaskStoreTTL = 3 * time.Hour
)

// boundedTaskStore is a size- and TTL-bounded a2asrv.TaskStore replacement for the default
// unbounded in-memory store. It clones tasks with a lightweight structural copy (instead of
// gob deep copies), strips inline base64 FileBytes before persisting snapshots, and evicts
// least-recently-used entries past maxEntries or idle past ttl.
type boundedTaskStore struct {
	mu         sync.Mutex
	entries    map[a2a.TaskID]*boundedTaskEntry
	lru        *list.List // front = most recently used
	maxEntries int
	ttl        time.Duration
	now        func() time.Time
}

type boundedTaskEntry struct {
	task        *a2a.Task
	version     a2a.TaskVersion
	lastUpdated time.Time
	elem        *list.Element
}

var _ a2asrv.TaskStore = (*boundedTaskStore)(nil)

func newBoundedTaskStore(maxEntries int, ttl time.Duration) *boundedTaskStore {
	if maxEntries <= 0 {
		maxEntries = hostedTaskStoreMaxEntries
	}
	if ttl <= 0 {
		ttl = hostedTaskStoreTTL
	}
	return &boundedTaskStore{
		entries:    make(map[a2a.TaskID]*boundedTaskEntry),
		lru:        list.New(),
		maxEntries: maxEntries,
		ttl:        ttl,
		now:        time.Now,
	}
}

func (s *boundedTaskStore) Save(_ context.Context, task *a2a.Task, _ a2a.Event, _ *a2a.Task, prevVersion a2a.TaskVersion) (a2a.TaskVersion, error) {
	if task == nil || task.ID == "" {
		return a2a.TaskVersionMissing, fmt.Errorf("task id is required")
	}
	snapshot := cloneTaskForStore(task)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.evictExpiredLocked(now)

	version := a2a.TaskVersion(1)
	if existing, ok := s.entries[task.ID]; ok {
		if prevVersion != a2a.TaskVersionMissing && existing.version != prevVersion {
			return a2a.TaskVersionMissing, a2a.ErrConcurrentTaskModification
		}
		version = existing.version + 1
		existing.task = snapshot
		existing.version = version
		existing.lastUpdated = now
		s.lru.MoveToFront(existing.elem)
		return version, nil
	}

	entry := &boundedTaskEntry{task: snapshot, version: version, lastUpdated: now}
	entry.elem = s.lru.PushFront(entry)
	s.entries[task.ID] = entry
	s.evictOverflowLocked()
	return version, nil
}

func (s *boundedTaskStore) Get(_ context.Context, taskID a2a.TaskID) (*a2a.Task, a2a.TaskVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.evictExpiredLocked(now)
	entry, ok := s.entries[taskID]
	if !ok {
		return nil, a2a.TaskVersionMissing, a2a.ErrTaskNotFound
	}
	entry.lastUpdated = now
	s.lru.MoveToFront(entry.elem)
	return cloneTaskForStore(entry.task), entry.version, nil
}

func (s *boundedTaskStore) List(_ context.Context, req *a2a.ListTasksRequest) (*a2a.ListTasksResponse, error) {
	if req == nil {
		req = &a2a.ListTasksRequest{}
	}
	pageSize := req.PageSize
	if pageSize == 0 {
		pageSize = 50
	} else if pageSize < 1 || pageSize > 100 {
		return nil, fmt.Errorf("page size must be between 1 and 100 inclusive, got %d", pageSize)
	}
	if req.HistoryLength < 0 {
		return nil, fmt.Errorf("history length must be non-negative integer, got %d", req.HistoryLength)
	}
	offset := 0
	if req.PageToken != "" {
		parsed, err := strconv.Atoi(req.PageToken)
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("invalid page token")
		}
		offset = parsed
	}

	s.mu.Lock()
	now := s.now()
	s.evictExpiredLocked(now)
	type item struct {
		task *a2a.Task
		at   time.Time
	}
	items := make([]item, 0, len(s.entries))
	for _, entry := range s.entries {
		t := entry.task
		if req.ContextID != "" && t.ContextID != req.ContextID {
			continue
		}
		if req.Status != "" && t.Status.State != req.Status {
			continue
		}
		if req.LastUpdatedAfter != nil && !entry.lastUpdated.After(*req.LastUpdatedAfter) {
			continue
		}
		items = append(items, item{task: entry.task, at: entry.lastUpdated})
	}
	s.mu.Unlock()

	// Most recently updated first, deterministic tie-break on task ID.
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			a, b := items[j-1], items[j]
			if b.at.After(a.at) || (b.at.Equal(a.at) && string(b.task.ID) > string(a.task.ID)) {
				items[j-1], items[j] = items[j], items[j-1]
			} else {
				break
			}
		}
	}

	total := len(items)
	if offset > total {
		offset = total
	}
	end := offset + pageSize
	if end > total {
		end = total
	}
	resp := &a2a.ListTasksResponse{
		TotalSize: total,
		PageSize:  pageSize,
	}
	for _, it := range items[offset:end] {
		resp.Tasks = append(resp.Tasks, cloneTaskForStore(it.task))
	}
	if end < total {
		resp.NextPageToken = strconv.Itoa(end)
	}
	return resp, nil
}

func (s *boundedTaskStore) evictExpiredLocked(now time.Time) {
	if s.ttl <= 0 {
		return
	}
	cutoff := now.Add(-s.ttl)
	for elem := s.lru.Back(); elem != nil; {
		prev := elem.Prev()
		entry := elem.Value.(*boundedTaskEntry)
		if entry.lastUpdated.After(cutoff) {
			break // LRU list is ordered by recency, so everything before is fresher.
		}
		delete(s.entries, entry.task.ID)
		s.lru.Remove(elem)
		elem = prev
	}
}

func (s *boundedTaskStore) evictOverflowLocked() {
	for len(s.entries) > s.maxEntries {
		elem := s.lru.Back()
		if elem == nil {
			return
		}
		entry := elem.Value.(*boundedTaskEntry)
		delete(s.entries, entry.task.ID)
		s.lru.Remove(elem)
	}
}

// cloneTaskForStore returns a structural copy of task with inline base64 FileBytes stripped.
func cloneTaskForStore(task *a2a.Task) *a2a.Task {
	if task == nil {
		return nil
	}
	out := &a2a.Task{
		ID:        task.ID,
		ContextID: task.ContextID,
		Metadata:  cloneAnyMap(task.Metadata),
	}
	if len(task.Artifacts) > 0 {
		out.Artifacts = make([]*a2a.Artifact, 0, len(task.Artifacts))
		for _, a := range task.Artifacts {
			if a == nil {
				continue
			}
			cp := &a2a.Artifact{
				ID:          a.ID,
				Description: a.Description,
				Name:        a.Name,
				Extensions:  cloneStrings(a.Extensions),
				Metadata:    cloneAnyMap(a.Metadata),
				Parts:       cloneParts(a.Parts),
			}
			out.Artifacts = append(out.Artifacts, cp)
		}
	}
	if len(task.History) > 0 {
		out.History = make([]*a2a.Message, 0, len(task.History))
		for _, m := range task.History {
			if m == nil {
				continue
			}
			out.History = append(out.History, cloneMessage(m))
		}
	}
	out.Status = cloneStatus(task.Status)
	return out
}

func cloneStatus(st a2a.TaskStatus) a2a.TaskStatus {
	out := a2a.TaskStatus{State: st.State, Message: cloneMessage(st.Message)}
	if st.Timestamp != nil {
		ts := *st.Timestamp
		out.Timestamp = &ts
	}
	return out
}

func cloneMessage(m *a2a.Message) *a2a.Message {
	if m == nil {
		return nil
	}
	return &a2a.Message{
		ID:             m.ID,
		ContextID:      m.ContextID,
		Extensions:     cloneStrings(m.Extensions),
		Metadata:       cloneAnyMap(m.Metadata),
		Parts:          cloneParts(m.Parts),
		ReferenceTasks: append([]a2a.TaskID(nil), m.ReferenceTasks...),
		Role:           m.Role,
		TaskID:         m.TaskID,
	}
}

func cloneParts[T ~[]a2a.Part](parts T) a2a.ContentParts {
	if len(parts) == 0 {
		return nil
	}
	out := make(a2a.ContentParts, 0, len(parts))
	for _, p := range parts {
		switch v := p.(type) {
		case a2a.TextPart:
			out = append(out, a2a.TextPart{Text: v.Text, Metadata: cloneAnyMap(v.Metadata)})
		case *a2a.TextPart:
			if v != nil {
				out = append(out, a2a.TextPart{Text: v.Text, Metadata: cloneAnyMap(v.Metadata)})
			}
		case a2a.DataPart:
			out = append(out, a2a.DataPart{Data: cloneAnyMap(v.Data), Metadata: cloneAnyMap(v.Metadata)})
		case *a2a.DataPart:
			if v != nil {
				out = append(out, a2a.DataPart{Data: cloneAnyMap(v.Data), Metadata: cloneAnyMap(v.Metadata)})
			}
		case a2a.FilePart:
			out = append(out, cloneFilePart(v))
		case *a2a.FilePart:
			if v != nil {
				out = append(out, cloneFilePart(*v))
			}
		}
	}
	return out
}

// cloneFilePart copies a file part and strips inline base64 payloads so task snapshots never
// retain large binary blobs in memory.
func cloneFilePart(p a2a.FilePart) a2a.FilePart {
	out := a2a.FilePart{Metadata: cloneAnyMap(p.Metadata)}
	switch f := p.File.(type) {
	case a2a.FileBytes:
		out.File = a2a.FileBytes{FileMeta: f.FileMeta, Bytes: ""}
	case *a2a.FileBytes:
		if f != nil {
			out.File = a2a.FileBytes{FileMeta: f.FileMeta, Bytes: ""}
		}
	case a2a.FileURI:
		out.File = a2a.FileURI{FileMeta: f.FileMeta, URI: f.URI}
	case *a2a.FileURI:
		if f != nil {
			out.File = a2a.FileURI{FileMeta: f.FileMeta, URI: f.URI}
		}
	}
	return out
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneAnyMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneAnyValue(v)
	}
	return out
}

func cloneAnyValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneAnyMap(val)
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = cloneAnyValue(item)
		}
		return out
	case []string:
		return cloneStrings(val)
	case string, bool, int, int64, float64, nil:
		return val
	default:
		// Unknown structs/pointers are treated as immutable leaves.
		return val
	}
}
