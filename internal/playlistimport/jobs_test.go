package playlistimport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ebenderooock/loom/internal/libraries"
	"github.com/ebenderooock/loom/internal/metadata/musicbrainz"
	"github.com/ebenderooock/loom/internal/music"
)

const (
	jobPlaylistID = "0123456789ABCDEFGHIJKL"
	jobTrackBody  = `{"items":[{"item":{"type":"track","name":"Synthetic song","artists":[{"name":"Synthetic artist"}],"album":{"name":"Synthetic album"},"external_ids":{"isrc":"USABC1234567"}}}],"next":null}`
)

type blockingISRCSource struct {
	started chan struct{}
	release chan struct{}
}

func (s *blockingISRCSource) GetISRCRecordings(ctx context.Context, _ string) (*musicbrainz.ISRCResponse, error) {
	select {
	case <-s.started:
	default:
		close(s.started)
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.release:
		return &musicbrainz.ISRCResponse{Recordings: []musicbrainz.ISRCRecording{{
			ID: "synthetic-recording", Title: "Synthetic song",
			Artists: []musicbrainz.ArtistCreditResponse{{
				Artist: musicbrainz.ArtistResponse{Name: "Synthetic artist"},
			}},
			Releases: []musicbrainz.ISRCRelease{{
				ID: "synthetic-release", Title: "Synthetic album",
				ReleaseGroup: &musicbrainz.ReleaseGroupResponse{ID: "synthetic-group"},
			}},
		}}}, nil
	}
}

type jobLibraries struct{}

func (jobLibraries) List(context.Context) ([]libraries.Library, error) {
	return []libraries.Library{{ID: "library-id", MediaType: "music"}}, nil
}

type jobMusicService struct {
	music.Service
	added []string
}

func (s *jobMusicService) ListAudioQualityProfiles(context.Context) ([]*music.AudioQualityProfile, error) {
	return []*music.AudioQualityProfile{{ID: "quality-id"}}, nil
}

func (s *jobMusicService) GetAlbumByMBID(context.Context, string) (*music.Album, error) {
	return nil, nil
}

func (s *jobMusicService) AddAlbum(_ context.Context, req music.AddAlbumRequest) (*music.Album, error) {
	s.added = append(s.added, req.MBID)
	return &music.Album{ID: "album-id", LibraryID: req.LibraryID, Monitored: true}, nil
}

func newJobService(t *testing.T, source ISRCSource, transport http.RoundTripper) (*SpotifyService, *jobMusicService) {
	t.Helper()
	musicSvc := &jobMusicService{}
	service := NewSpotifyService(
		serviceTestDB(t), "sqlite", strings.Repeat("k", 32), source, musicSvc, jobLibraries{}, transport,
	)
	if err := service.Configure("synthetic-client", "synthetic-secret", "https://example.test/music/import"); err != nil {
		t.Fatal(err)
	}
	credentials, err := service.store.Get()
	if err != nil {
		t.Fatal(err)
	}
	credentials.AccessToken = "synthetic-access"
	credentials.RefreshToken = "synthetic-refresh"
	credentials.AccessTokenExpiresAt = time.Now().Add(time.Hour)
	credentials.RefreshTokenExpiresAt = time.Now().AddDate(0, 6, 0)
	if err := service.store.Save(credentials); err != nil {
		t.Fatal(err)
	}
	return service, musicSvc
}

func spotifyPlaylistTransport() http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.spotify.com" ||
			r.Header.Get("Authorization") != "Bearer synthetic-access" {
			return response(http.StatusUnauthorized, `{"error":"unauthorized"}`), nil
		}
		return response(http.StatusOK, jobTrackBody), nil
	})
}

func TestImportEndpointReturnsBeforeSlowWorkAndExposesProgressAndResults(t *testing.T) {
	source := &blockingISRCSource{started: make(chan struct{}), release: make(chan struct{})}
	service, musicSvc := newJobService(t, source, spotifyPlaylistTransport())
	router := Router(service)
	defer shutdownJobService(t, service)

	requestCtx, cancelRequest := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/import", strings.NewReader(
		`{"playlistId":"`+jobPlaylistID+`","destination":{"libraryId":"library-id","qualityProfileId":"quality-id"}}`,
	)).WithContext(requestCtx)
	responseRecorder := httptest.NewRecorder()
	start := time.Now()
	router.ServeHTTP(responseRecorder, req)
	elapsed := time.Since(start)
	cancelRequest()
	if responseRecorder.Code != http.StatusAccepted || elapsed >= time.Second {
		t.Fatalf("POST /import blocked or failed: status=%d elapsed=%s body=%s",
			responseRecorder.Code, elapsed, responseRecorder.Body.String())
	}
	if responseRecorder.Header().Get("Location") == "" {
		t.Fatal("accepted job has no Location header")
	}
	var accepted struct {
		Data PlaylistImportJob `json:"data"`
	}
	if err := json.Unmarshal(responseRecorder.Body.Bytes(), &accepted); err != nil || accepted.Data.ID == "" {
		t.Fatalf("invalid accepted-job response: %#v err=%v", accepted, err)
	}

	select {
	case <-source.started:
	case <-time.After(time.Second):
		t.Fatal("background job did not reach MusicBrainz")
	}
	active := service.GetImportJob(accepted.Data.ID, 0, 1)
	if active == nil || active.Status != "running" || active.Phase != "processing" ||
		active.Total != 1 || active.Processed != 0 {
		t.Fatalf("unexpected in-progress snapshot: %#v", active)
	}

	busyReq := httptest.NewRequest(http.MethodPost, "/import", strings.NewReader(
		`{"playlistId":"`+jobPlaylistID+`","destination":{"libraryId":"library-id","qualityProfileId":"quality-id"}}`,
	))
	busyResponse := httptest.NewRecorder()
	router.ServeHTTP(busyResponse, busyReq)
	if busyResponse.Code != http.StatusTooManyRequests {
		t.Fatalf("second concurrent import status=%d body=%s", busyResponse.Code, busyResponse.Body.String())
	}

	close(source.release)
	completed := waitForImportJob(t, service, accepted.Data.ID, "completed")
	if completed.Total != 1 || completed.Processed != 1 {
		t.Fatalf("unexpected completed progress: %#v", completed)
	}
	page := service.GetImportJob(accepted.Data.ID, 0, 1)
	if page == nil || len(page.Results) != 1 || page.NextOffset != 1 ||
		page.Results[0].Status != "added" || page.Results[0].AlbumID != "album-id" {
		t.Fatalf("unexpected retained result page: %#v", page)
	}
	if len(musicSvc.added) != 1 || musicSvc.added[0] != "synthetic-group" {
		t.Fatalf("library adds=%v", musicSvc.added)
	}
}

func TestImportJobEndpointReturnsPagedResults(t *testing.T) {
	source := &blockingISRCSource{started: make(chan struct{}), release: make(chan struct{})}
	close(source.release)
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
		if err != nil {
			t.Fatalf("invalid playlist offset: %v", err)
		}
		count := min(50, 101-offset)
		var body strings.Builder
		body.WriteString(`{"items":[`)
		for i := 0; i < count; i++ {
			if i > 0 {
				body.WriteByte(',')
			}
			body.WriteString(`{"item":{"type":"episode","name":"Synthetic episode"}}`)
		}
		body.WriteString(`],"next":`)
		if offset+count < 101 {
			body.WriteString(`"https://api.spotify.com/v1/next"`)
		} else {
			body.WriteString("null")
		}
		body.WriteByte('}')
		return response(http.StatusOK, body.String()), nil
	})
	service, _ := newJobService(t, source, transport)
	router := Router(service)
	defer shutdownJobService(t, service)

	startResponse := httptest.NewRecorder()
	router.ServeHTTP(startResponse, httptest.NewRequest(http.MethodPost, "/import", strings.NewReader(
		`{"playlistId":"`+jobPlaylistID+`","destination":{"libraryId":"library-id","qualityProfileId":"quality-id"}}`,
	)))
	if startResponse.Code != http.StatusAccepted {
		t.Fatalf("start status=%d body=%s", startResponse.Code, startResponse.Body.String())
	}
	var accepted struct {
		Data PlaylistImportJob `json:"data"`
	}
	if err := json.Unmarshal(startResponse.Body.Bytes(), &accepted); err != nil || accepted.Data.ID == "" {
		t.Fatalf("invalid accepted-job response: %#v err=%v", accepted, err)
	}
	if job := waitForImportJob(t, service, accepted.Data.ID, "completed"); job.Processed != 101 {
		t.Fatalf("unexpected completed result count: %#v", job)
	}

	pageResponse := httptest.NewRecorder()
	router.ServeHTTP(pageResponse, httptest.NewRequest(
		http.MethodGet, "/imports/"+accepted.Data.ID+"?offset=100&limit=10", nil,
	))
	if pageResponse.Code != http.StatusOK {
		t.Fatalf("result page status=%d body=%s", pageResponse.Code, pageResponse.Body.String())
	}
	var page struct {
		Data PlaylistImportJob `json:"data"`
	}
	if err := json.Unmarshal(pageResponse.Body.Bytes(), &page); err != nil ||
		len(page.Data.Results) != 1 || page.Data.NextOffset != 101 ||
		page.Data.Results[0].Status != "skipped" {
		t.Fatalf("unexpected final result page: %#v err=%v", page, err)
	}
}

func TestImportJobCancellationStopsFutureWorkAndPreservesSafeResults(t *testing.T) {
	source := &blockingISRCSource{started: make(chan struct{}), release: make(chan struct{})}
	service, musicSvc := newJobService(t, source, spotifyPlaylistTransport())
	defer shutdownJobService(t, service)

	job, err := service.StartImport(context.Background(), jobPlaylistID, Destination{
		LibraryID: "library-id", QualityProfileID: "quality-id",
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-source.started:
	case <-time.After(time.Second):
		t.Fatal("background job did not reach MusicBrainz")
	}
	if cancelled := service.CancelImportJob(job.ID); cancelled == nil || cancelled.Status != "cancelling" {
		t.Fatalf("cancel request not recorded: %#v", cancelled)
	}
	final := waitForImportJob(t, service, job.ID, "cancelled")
	if final.Error == "" || strings.Contains(final.Error, "synthetic-access") ||
		len(musicSvc.added) != 0 {
		t.Fatalf("unsafe or partial cancellation state: job=%#v adds=%v", final, musicSvc.added)
	}
}

func TestImportJobFailureDoesNotExposeProviderBody(t *testing.T) {
	service, _ := newJobService(t, &blockingISRCSource{
		started: make(chan struct{}), release: make(chan struct{}),
	}, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(http.StatusForbidden, `{"error":"secret-provider-detail","client_secret":"synthetic-secret"}`), nil
	}))
	defer shutdownJobService(t, service)

	job, err := service.StartImport(context.Background(), jobPlaylistID, Destination{
		LibraryID: "library-id", QualityProfileID: "quality-id",
	})
	if err != nil {
		t.Fatal(err)
	}
	final := waitForImportJob(t, service, job.ID, "failed")
	if strings.Contains(final.Error, "secret-provider-detail") ||
		strings.Contains(final.Error, "synthetic-secret") {
		t.Fatalf("job exposed provider response: %#v", final)
	}
}

func TestImportJobShutdownCancelsWorkAndRejectsNewJobs(t *testing.T) {
	source := &blockingISRCSource{started: make(chan struct{}), release: make(chan struct{})}
	service, musicSvc := newJobService(t, source, spotifyPlaylistTransport())

	job, err := service.StartImport(context.Background(), jobPlaylistID, Destination{
		LibraryID: "library-id", QualityProfileID: "quality-id",
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-source.started:
	case <-time.After(time.Second):
		t.Fatal("background job did not reach MusicBrainz")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := service.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if final := waitForImportJob(t, service, job.ID, "cancelled"); final == nil {
		t.Fatal("shutdown lost final job status")
	}
	if _, err := service.StartImport(context.Background(), jobPlaylistID, Destination{
		LibraryID: "library-id", QualityProfileID: "quality-id",
	}); !errors.Is(err, ErrImportJobsStopped) {
		t.Fatalf("new import after shutdown: err=%v", err)
	}
	if len(musicSvc.added) != 0 {
		t.Fatalf("shutdown continued adding albums: %v", musicSvc.added)
	}
}

func waitForImportJob(t *testing.T, service *SpotifyService, id, status string) *PlaylistImportJob {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		job := service.GetImportJob(id, 0, maxImportJobPage)
		if job != nil && job.Status == status {
			return job
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("playlist import did not reach %q", status)
	return nil
}

func shutdownJobService(t *testing.T, service *SpotifyService) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := service.Shutdown(ctx); err != nil {
		t.Errorf("playlist import service shutdown: %v", err)
	}
}
