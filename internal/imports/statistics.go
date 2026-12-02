package imports

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/ebenderooock/loom/internal/downloads"
	"github.com/ebenderooock/loom/internal/indexerstats"
)

func (p *ImportPipeline) observeImport(ctx context.Context, ev *downloads.DownloadCompletedEvent, paths []string, importErr error) {
	if p.statistics == nil {
		return
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	id, err := p.statistics.FindAttempt(saveCtx, ev.ClientID, ev.DownloadID)
	if err != nil {
		p.statistics.Warn(saveCtx, err)
		return
	}
	outcome, responsibility := indexerstats.ImportSuccess, indexerstats.ResponsibilityNone
	if importErr == nil && len(paths) == 0 {
		outcome, responsibility = indexerstats.ImportFailed, indexerstats.ResponsibilityPolicy
	}
	if importErr != nil {
		outcome, responsibility = indexerstats.ImportFailed, indexerstats.ResponsibilityUnknown
		if len(paths) > 0 {
			outcome = indexerstats.ImportPartial
		}
		switch {
		case errors.Is(importErr, errImportPendingReview):
			outcome, responsibility = indexerstats.ImportReview, indexerstats.ResponsibilityPolicy
		case errors.Is(importErr, ErrNoMatch), errors.Is(importErr, ErrDestinationExists), errors.Is(importErr, errImportSkipped):
			responsibility = indexerstats.ResponsibilityPolicy
		case errors.Is(importErr, os.ErrPermission), errors.Is(importErr, os.ErrNotExist):
			responsibility = indexerstats.ResponsibilityApplication
		}
	}
	// Import/check failures do not establish that the provider misrepresented
	// its release. Independent content verification is required for evidence.
	p.statistics.Warn(saveCtx, p.statistics.Import(saveCtx, id, outcome, responsibility, indexerstats.Evidence{}))
}

func (p *ImportPipeline) observeImportJob(ctx context.Context, job *ImportJob, status JobStatus) {
	if p.statistics == nil || job.workflowID == "" {
		return
	}
	var clientID, downloadID string
	err := p.db.QueryRowContext(ctx, `SELECT COALESCE(download_client_id,''),COALESCE(download_id,'') FROM workflows WHERE id=$1`,
		job.workflowID).Scan(&clientID, &downloadID)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err != nil {
		p.statistics.Warn(ctx, err)
		return
	}
	id, err := p.statistics.FindAttempt(ctx, clientID, downloadID)
	if err != nil {
		p.statistics.Warn(ctx, err)
		return
	}
	outcome := indexerstats.ImportPending
	switch status {
	case JobImported:
		outcome = indexerstats.ImportSuccess
	case JobPendingReview:
		outcome = indexerstats.ImportReview
	case JobFailed:
		outcome = indexerstats.ImportFailed
		if job.ImportedFiles > 0 {
			outcome = indexerstats.ImportPartial
		}
	}
	p.statistics.Warn(ctx, p.statistics.Import(ctx, id, outcome, indexerstats.ResponsibilityUnknown, indexerstats.Evidence{}))
}
