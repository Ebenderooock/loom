package playlistimport

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	importJobRetention   = time.Hour
	maxImportJobDuration = 30 * time.Minute
	maxImportJobs        = 8
	maxActiveImports     = 1
	maxImportJobPage     = 100
)

var (
	// ErrImportJobsBusy indicates that another import is already running.
	ErrImportJobsBusy = errors.New("a playlist import is already running; wait for it to finish")
	// ErrImportJobsStopped indicates that the import queue is shutting down.
	ErrImportJobsStopped = errors.New("playlist importing is shutting down")
)

// PlaylistImportJob is an in-memory job snapshot. Results are returned in
// bounded pages and retained for a short period after completion.
type PlaylistImportJob struct {
	ID          string     `json:"id"`
	Status      string     `json:"status"`
	Phase       string     `json:"phase"`
	Total       int        `json:"total"`
	Processed   int        `json:"processed"`
	Error       string     `json:"error,omitempty"`
	Results     []Result   `json:"results"`
	NextOffset  int        `json:"nextOffset"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	CompletedAt *time.Time `json:"completedAt,omitempty"`
}

type importJobTask struct {
	job      PlaylistImportJob
	cancel   context.CancelFunc
	finished bool
}

type importJobQueue struct {
	mu      sync.RWMutex
	tasks   map[string]*importJobTask
	wg      sync.WaitGroup
	stopped bool
}

func newImportJobQueue() *importJobQueue {
	return &importJobQueue{tasks: make(map[string]*importJobTask)}
}

// StartImport returns immediately with a job ID. Request cancellation does not
// cancel work after the accepted response; explicit cancellation and service
// shutdown still cancel the detached job context.
func (s *SpotifyService) StartImport(ctx context.Context, playlistID string, destination Destination) (*PlaylistImportJob, error) {
	if !validSpotifyID(playlistID) {
		return nil, errors.New("invalid Spotify playlist ID")
	}
	if destination.LibraryID == "" || destination.QualityProfileID == "" {
		return nil, errors.New("a music library and quality profile are required")
	}
	q := s.importJobs
	if q == nil {
		return nil, ErrImportJobsStopped
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopped {
		return nil, ErrImportJobsStopped
	}
	now := time.Now().UTC()
	pruneImportJobs(q, now)
	active := 0
	for _, task := range q.tasks {
		if !task.finished {
			active++
		}
	}
	if active >= maxActiveImports {
		return nil, ErrImportJobsBusy
	}
	for len(q.tasks) >= maxImportJobs {
		var oldest *importJobTask
		for _, task := range q.tasks {
			if task.finished && (oldest == nil || task.job.UpdatedAt.Before(oldest.job.UpdatedAt)) {
				oldest = task
			}
		}
		if oldest == nil {
			return nil, ErrImportJobsBusy
		}
		delete(q.tasks, oldest.job.ID)
	}

	jobCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), maxImportJobDuration)
	task := &importJobTask{
		job: PlaylistImportJob{
			ID: uuid.NewString(), Status: "queued", Phase: "queued",
			Results: []Result{}, CreatedAt: now, UpdatedAt: now,
		},
		cancel: cancel,
	}
	q.tasks[task.job.ID] = task
	q.wg.Add(1)
	go s.runImportJob(jobCtx, task, playlistID, destination)
	snapshot := importJobPage(task, 0, maxImportJobPage)
	return &snapshot, nil
}

// GetImportJob returns a bounded page of the job's current result snapshot.
func (s *SpotifyService) GetImportJob(id string, offset, limit int) *PlaylistImportJob {
	q := s.importJobs
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	pruneImportJobs(q, time.Now().UTC())
	task := q.tasks[id]
	if task == nil {
		return nil
	}
	snapshot := importJobPage(task, offset, limit)
	return &snapshot
}

// CancelImportJob requests cancellation. Completed per-item results are
// preserved; library changes already made are not rolled back.
func (s *SpotifyService) CancelImportJob(id string) *PlaylistImportJob {
	q := s.importJobs
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	pruneImportJobs(q, time.Now().UTC())
	task := q.tasks[id]
	if task == nil {
		return nil
	}
	if !task.finished && task.job.Status != "cancelling" {
		task.job.Status = "cancelling"
		task.job.Phase = "cancelling"
		task.job.UpdatedAt = time.Now().UTC()
		task.cancel()
	}
	snapshot := importJobPage(task, 0, maxImportJobPage)
	return &snapshot
}

func (s *SpotifyService) runImportJob(ctx context.Context, task *importJobTask, playlistID string, destination Destination) {
	defer s.importJobs.wg.Done()
	defer task.cancel()
	defer func() {
		if recover() == nil {
			return
		}
		q := s.importJobs
		q.mu.Lock()
		if !task.finished {
			now := time.Now().UTC()
			task.finished = true
			task.job.Status = "failed"
			task.job.Phase = "failed"
			task.job.Error = "Playlist import stopped unexpectedly. Completed item results are retained; some items may already have been added."
			task.job.UpdatedAt = now
			task.job.CompletedAt = &now
		}
		q.mu.Unlock()
	}()
	s.updateImportJob(task, Progress{Phase: "validating"})
	_, err := s.importWithProgress(ctx, playlistID, destination, func(progress Progress) {
		s.updateImportJob(task, progress)
	})

	q := s.importJobs
	q.mu.Lock()
	now := time.Now().UTC()
	task.finished = true
	task.job.UpdatedAt = now
	task.job.CompletedAt = &now
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		task.job.Status = "failed"
		task.job.Phase = "failed"
		task.job.Error = "Playlist import exceeded its 30-minute time limit. Completed item results are retained; some items may already have been added."
	case ctx.Err() != nil:
		task.job.Status = "cancelled"
		task.job.Phase = "cancelled"
		task.job.Error = "Import cancelled. Items already added remain in the library; completed results are retained."
	case err != nil:
		task.job.Status = "failed"
		task.job.Phase = "failed"
		task.job.Error = safeImportJobError(err)
	default:
		task.job.Status = "completed"
		task.job.Phase = "completed"
	}
	q.mu.Unlock()
}

func (s *SpotifyService) updateImportJob(task *importJobTask, progress Progress) {
	q := s.importJobs
	q.mu.Lock()
	defer q.mu.Unlock()
	if task.finished {
		return
	}
	if task.job.Status != "cancelling" {
		task.job.Status = "running"
		task.job.Phase = progress.Phase
	}
	if progress.Total >= 0 {
		task.job.Total = progress.Total
	}
	if progress.Result != nil {
		task.job.Results = append(task.job.Results, *progress.Result)
		task.job.Processed = len(task.job.Results)
	}
	task.job.UpdatedAt = time.Now().UTC()
}

func (s *SpotifyService) cancelActiveImportJobs() {
	q := s.importJobs
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, task := range q.tasks {
		if !task.finished {
			task.job.Status = "cancelling"
			task.job.Phase = "cancelling"
			task.job.UpdatedAt = time.Now().UTC()
			task.cancel()
		}
	}
}

// Shutdown rejects new imports, cancels running work, and waits only until ctx
// expires. It is called by the server during graceful shutdown.
func (s *SpotifyService) Shutdown(ctx context.Context) error {
	q := s.importJobs
	if q == nil {
		return nil
	}
	q.mu.Lock()
	q.stopped = true
	for _, task := range q.tasks {
		if !task.finished {
			task.cancel()
		}
	}
	q.mu.Unlock()

	done := make(chan struct{})
	go func() {
		q.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func pruneImportJobs(q *importJobQueue, now time.Time) {
	for id, task := range q.tasks {
		if task.finished && now.Sub(task.job.UpdatedAt) > importJobRetention {
			delete(q.tasks, id)
		}
	}
}

func importJobPage(task *importJobTask, offset, limit int) PlaylistImportJob {
	job := task.job
	offset = max(0, min(offset, len(job.Results)))
	if limit <= 0 {
		limit = maxImportJobPage
	}
	limit = min(limit, maxImportJobPage)
	end := min(offset+limit, len(job.Results))
	job.Results = append([]Result{}, job.Results[offset:end]...)
	job.NextOffset = end
	return job
}

func safeImportJobError(err error) string {
	switch {
	case errors.Is(err, ErrEncryptionUnavailable):
		return ErrEncryptionUnavailable.Error()
	case errors.Is(err, ErrReauthorizationRequired):
		return ErrReauthorizationRequired.Error()
	case strings.HasPrefix(err.Error(), "Spotify denied access"):
		return err.Error()
	case strings.HasPrefix(err.Error(), "Spotify playlist exceeds"):
		return err.Error()
	case strings.HasPrefix(err.Error(), "invalid Spotify playlist ID"),
		strings.HasPrefix(err.Error(), "a music library"),
		strings.HasPrefix(err.Error(), "selected Loom library"),
		strings.HasPrefix(err.Error(), "selected music"):
		return err.Error()
	default:
		return "Playlist import failed. Check the Spotify connection and try again. Completed item results are retained."
	}
}
