package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"peperate/internal/maps"
	"peperate/internal/points"
)

const (
	mapImportsMP1 = "/api/v1/admin/worlds/mp1/map-imports"
	mapImportsMP2 = "/api/v1/admin/worlds/mp2/map-imports"
	mapTestPoint  = "/api/v1/worlds/mp1/points/demo-mp1-fountain"
)

type mapImportTest struct {
	profileTest
	imports               *maps.Imports
	privateDir, publicDir string
	admin, player         *http.Cookie
}

func newMapImportTest(t *testing.T) mapImportTest {
	t.Helper()
	fixture := newProfileTest(t)
	t.Setenv("DISCORD_ADMIN_USER_IDS", "501")
	root := t.TempDir()
	privateDir := filepath.Join(root, "private")
	publicDir := filepath.Join(root, "public")
	imports := maps.NewImportsAt(fixture.db, privateDir, publicDir)
	fixture.handler = newHandler(fixture.db, filepath.Join(root, "point-photos"), imports)
	fixture.account("501", "map.admin", "absent")
	fixture.account("502", "map.player", "confirmed")
	return mapImportTest{fixture, imports, privateDir, publicDir, fixture.session("501"), fixture.session("502")}
}

func TestMapImportPreviewsAndActivatesOneWorld(t *testing.T) {
	test := newMapImportTest(t)
	seedReviewPoints(t, test.db)
	_, err := test.db.Exec(t.Context(), `INSERT INTO point_authors (point_id, position, display_name, discord_user_id)
		VALUES ('demo-mp1-fountain', 0, 'MapBuilder', '502')`)
	if err != nil {
		t.Fatal(err)
	}
	card := test.point()
	if card.X != -64 || card.Z != 80 || len(card.Authors) != 1 || card.Authors[0].Name != "MapBuilder" ||
		card.Rating.Count != 3 || len(card.Reviews) != 3 {
		t.Fatalf("unexpected point fixture: %+v", card)
	}

	oldPNG := testMapPNG(t, 320, 320, image.Point{})
	source := filepath.Join(t.TempDir(), "original.png")
	if err := os.WriteFile(source, oldPNG, 0600); err != nil {
		t.Fatal(err)
	}
	old, err := test.imports.Import(t.Context(), "mp1", source, 160, 160)
	if err != nil {
		t.Fatal(err)
	}
	other, err := test.imports.Import(t.Context(), "mp2", source, 128, 128)
	if err != nil {
		t.Fatal(err)
	}
	test.assertPublicMap("mp1", old)
	test.assertPublicMap("mp2", other)
	if legacy := test.list(mapImportsMP1); legacy.ActiveVersion == nil || *legacy.ActiveVersion != old.Version || len(legacy.Imports) != 0 {
		t.Fatalf("unexpected listing after CLI import: %+v", legacy)
	}

	// Game block (-64, 80) begins at pixel (64, 176) in the replacement.
	replacement := testMapPNG(t, 513, 513, image.Pt(64, 176))
	assertMapError(t, test.upload(mapImportsMP1, replacement, "128", "96", profileTestOrigin, nil), http.StatusUnauthorized, "login_required")
	assertMapError(t, test.upload(mapImportsMP1, replacement, "128", "96", profileTestOrigin, test.player), http.StatusForbidden, "admin_required")
	assertMapError(t, test.upload(mapImportsMP1, replacement, "128", "96", "", test.admin), http.StatusForbidden, "invalid_origin")
	job := test.queue(mapImportsMP1, replacement, "128", "96")
	jobPath := mapImportsMP1 + "/" + job.ID
	tilePath := jobPath + "/tiles/2/0/0.png"
	assertMapError(t, test.request("POST", jobPath+"/activate", profileTestOrigin, "", test.admin), http.StatusConflict, "map_import_not_ready")
	assertMapError(t, test.request("GET", tilePath, "", "", test.admin), http.StatusNotFound, "map_tile_not_found")
	assertMapError(t, test.upload(mapImportsMP2, replacement, "128", "96", profileTestOrigin, test.admin), http.StatusConflict, "map_import_busy")

	// A fresh worker also resumes queued jobs written by a previous process.
	test.startWorker(maps.NewImportsAt(test.db, test.privateDir, test.publicDir))
	ready := test.awaitStatus(mapImportsMP1, job.ID, "ready")
	want := maps.NewMetadata("mp1", job.ID, 513, 128, 96)
	preview := want
	preview.TileURL = jobPath + "/tiles/{z}/{x}/{y}.png"
	if ready.Map == nil || *ready.Map != preview || ready.Error != nil {
		t.Fatalf("unexpected preview: %+v", ready)
	}
	for _, path := range []string{mapImportsMP1, tilePath} {
		assertMapError(t, test.request("GET", path, "", "", nil), http.StatusUnauthorized, "login_required")
		assertMapError(t, test.request("GET", path, "", "", test.player), http.StatusForbidden, "admin_required")
	}
	assertMapError(t, test.request("POST", jobPath+"/activate", profileTestOrigin, "", nil), http.StatusUnauthorized, "login_required")
	assertMapError(t, test.request("POST", jobPath+"/activate", profileTestOrigin, "", test.player), http.StatusForbidden, "admin_required")
	assertMapError(t, test.request("POST", jobPath+"/activate", "https://example.test", "", test.admin), http.StatusForbidden, "invalid_origin")
	assertMapError(t, test.request("POST", mapImportsMP2+"/"+job.ID+"/activate", profileTestOrigin, "", test.admin), http.StatusNotFound, "map_import_not_found")
	test.assertPublicMap("mp1", old)
	test.assertPublicMap("mp2", other)
	target := filepath.Join(test.publicDir, "maps", "mp1", job.ID)
	assertMapFileAbsent(t, target)
	response := test.request("GET", tilePath, "", "", test.admin)
	assertStatus(t, response, http.StatusOK)
	if response.Header().Get("Content-Type") != "image/png" || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unexpected preview headers: %v", response.Header())
	}
	tileBytes := bytes.Clone(response.Body.Bytes())
	tile, err := png.Decode(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if pixel := color.NRGBAModel.Convert(tile.At(64, 176)); pixel != mapTestColor {
		t.Fatalf("test block pixel = %v, want %v", pixel, mapTestColor)
	}

	// A conflicting but incomplete publication tree must not switch the world.
	if err := os.MkdirAll(target, 0755); err != nil {
		t.Fatal(err)
	}
	assertMapError(t, test.request("POST", jobPath+"/activate", profileTestOrigin, "", test.admin), http.StatusServiceUnavailable, "map_import_unavailable")
	test.assertPublicMap("mp1", old)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		activated := readTestJSON[struct{ Map maps.Metadata }](t,
			test.request("POST", jobPath+"/activate", profileTestOrigin, "", test.admin))
		if activated.Map != want {
			t.Fatalf("activated map = %+v, want %+v", activated.Map, want)
		}
	}
	test.assertPublicMap("mp1", want)
	test.assertPublicMap("mp2", other)
	if active := test.list(mapImportsMP1).ActiveVersion; active == nil || *active != job.ID {
		t.Fatalf("admin listing did not report active version %s", job.ID)
	}
	if after := test.point(); !reflect.DeepEqual(card, after) {
		t.Fatalf("point changed on activation: %+v; after: %+v", card, after)
	}
	published, err := os.ReadFile(filepath.Join(target, "2", "0", "0.png"))
	if err != nil || !bytes.Equal(tileBytes, published) {
		t.Fatalf("published tile differs from preview: %v", err)
	}
	reopened := test.request("GET", tilePath, "", "", test.admin)
	assertStatus(t, reopened, http.StatusOK)
	if !bytes.Equal(tileBytes, reopened.Body.Bytes()) {
		t.Fatal("activated version differs when reopened in preview")
	}
	assertMapFileAbsent(t, filepath.Join(test.publicDir, ".staging", "map-imports", "mp1", job.ID))
	original, err := os.ReadFile(filepath.Join(test.privateDir, "mp1", job.ID, "original.png"))
	if err != nil || !bytes.Equal(original, replacement) {
		t.Fatalf("original upload was not retained: %v", err)
	}
	if _, err := os.Stat(filepath.Join(test.publicDir, "maps", "mp1", old.Version, "0", "0", "0.png")); err != nil {
		t.Fatalf("previous version tile URL no longer works: %v", err)
	}
}

func TestMapImportFailureAndWorkerRecovery(t *testing.T) {
	test := newMapImportTest(t)
	original := testMapPNG(t, 2, 2, image.Point{})
	initial := test.queue(mapImportsMP1, original, "1", "1")
	stopWorker := test.startWorker(test.imports)
	test.awaitStatus(mapImportsMP1, initial.ID, "ready")
	active := readTestJSON[struct{ Map maps.Metadata }](t, test.request("POST", mapImportsMP1+"/"+initial.ID+"/activate", profileTestOrigin, "", test.admin)).Map

	assertMapError(t, test.upload(mapImportsMP1, original, "2147483648", "1", profileTestOrigin, test.admin), http.StatusBadRequest, "invalid_map_origin")
	assertMapError(t, test.upload(mapImportsMP1, nil, "1", "1", profileTestOrigin, test.admin), http.StatusBadRequest, "invalid_map_upload")
	large := httptest.NewRequest("POST", profileTestOrigin+mapImportsMP1, http.NoBody)
	large.ContentLength = maxMapRequestBytes + 1
	large.AddCookie(test.admin)
	large.Header.Set("Origin", profileTestOrigin)
	response := httptest.NewRecorder()
	test.handler.ServeHTTP(response, large)
	assertMapError(t, response, http.StatusRequestEntityTooLarge, "map_file_too_large")

	for _, invalid := range []struct {
		data []byte
		code string
	}{
		{[]byte("this is not a PNG"), "invalid_map_png"},
		{testMapPNG(t, 2, 3, image.Point{}), "invalid_map_dimensions"},
	} {
		job := test.queue(mapImportsMP1, invalid.data, "1", "1")
		failed := test.awaitStatus(mapImportsMP1, job.ID, "failed")
		assertFailedMapJob(t, failed, invalid.code)
		assertMapError(t, test.request("POST", mapImportsMP1+"/"+job.ID+"/activate", profileTestOrigin, "", test.admin), http.StatusConflict, "map_import_not_ready")
		test.assertPublicMap("mp1", active)
	}

	// Stop the worker and leave the records and files a crash could leave behind.
	// The fresh worker must report interruption and free the queue for a retry.
	stopWorker()
	queued := test.queue(mapImportsMP1, original, "1", "1")
	_, err := test.db.Exec(t.Context(), "UPDATE map_imports SET status='processing' WHERE id=$1", queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(test.publicDir, ".staging", "map-imports", "mp1", queued.ID)
	work := filepath.Join(test.publicDir, ".staging", "map-import-work", queued.ID)
	for _, tree := range []string{stage, work} {
		tile := filepath.Join(tree, "0", "0", "0.png")
		if err := os.MkdirAll(filepath.Dir(tile), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tile, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	assertMapError(t, test.request("GET", mapImportsMP1+"/"+queued.ID+"/tiles/0/0/0.png", "", "", test.admin), http.StatusNotFound, "map_tile_not_found")
	test.startWorker(maps.NewImportsAt(test.db, test.privateDir, test.publicDir))
	assertFailedMapJob(t, test.awaitStatus(mapImportsMP1, queued.ID, "failed"), "map_import_interrupted")
	retry := test.queue(mapImportsMP1, original, "1", "1")
	test.awaitStatus(mapImportsMP1, retry.ID, "ready")
	for _, path := range []string{stage, work, filepath.Join(test.privateDir, "mp1", queued.ID)} {
		assertMapFileAbsent(t, path)
	}
	test.assertPublicMap("mp1", active)
}

var mapTestColor = color.NRGBA{R: 32, G: 152, B: 90, A: 255}

func testMapPNG(t *testing.T, width, height int, block image.Point) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	img.SetNRGBA(block.X, block.Y, mapTestColor)
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func (test mapImportTest) upload(path string, image []byte, x, z, origin string, cookie *http.Cookie) *httptest.ResponseRecorder {
	test.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "map.png")
	if err == nil {
		_, err = part.Write(image)
	}
	if err != nil {
		test.t.Fatal(err)
	}
	for _, field := range []struct{ key, value string }{{"originX", x}, {"originZ", z}} {
		if err := form.WriteField(field.key, field.value); err != nil {
			test.t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		test.t.Fatal(err)
	}
	request := httptest.NewRequest("POST", profileTestOrigin+path, &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	test.handler.ServeHTTP(response, request)
	return response
}

func (test mapImportTest) queue(path string, image []byte, x, z string) maps.ImportJob {
	test.t.Helper()
	response := test.upload(path, image, x, z, profileTestOrigin, test.admin)
	assertStatus(test.t, response, http.StatusAccepted)
	var queued mapImportResponse
	if err := json.NewDecoder(response.Body).Decode(&queued); err != nil {
		test.t.Fatal(err)
	}
	job := queued.Import
	if job.ID == "" || job.Status != "queued" || job.Map != nil || job.Error != nil {
		test.t.Fatalf("unexpected queued job: %+v", job)
	}
	return job
}

func (test mapImportTest) list(path string) maps.ImportList {
	test.t.Helper()
	return readTestJSON[maps.ImportList](test.t, test.request("GET", path, "", "", test.admin))
}

func (test mapImportTest) startWorker(imports *maps.Imports) func() {
	ctx, cancel := context.WithCancel(test.t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		imports.Run(ctx)
	}()
	stop := func() {
		cancel()
		<-done
	}
	test.t.Cleanup(stop)
	return stop
}

func (test mapImportTest) awaitStatus(path, id, status string) maps.ImportJob {
	test.t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	last := "missing"
	for {
		for _, job := range test.list(path).Imports {
			if job.ID != id {
				continue
			}
			last = job.Status
			if last == status {
				return job
			}
			if last == "failed" {
				if job.Error != nil {
					test.t.Fatalf("map import failed before reaching %s: %s", status, *job.Error)
				}
				test.t.Fatalf("map import failed before reaching %s", status)
			}
		}
		select {
		case <-timer.C:
			test.t.Fatalf("map import status = %s, want %s", last, status)
		case <-ticker.C:
		}
	}
}

func (test mapImportTest) point() points.Detail {
	test.t.Helper()
	return readTestJSON[struct{ Point points.Detail }](test.t, test.request("GET", mapTestPoint, "", "", nil)).Point
}

func (test mapImportTest) assertPublicMap(world string, want maps.Metadata) {
	test.t.Helper()
	got := readTestJSON[struct{ Map *maps.Metadata }](test.t, test.request("GET", "/api/v1/worlds/"+world+"/map", "", "", nil)).Map
	if got == nil || *got != want {
		test.t.Fatalf("%s public map = %+v, want %+v", world, got, want)
	}
}

func assertMapError(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if response.Code != status || !strings.Contains(response.Body.String(), `"error":"`+code+`"`) {
		t.Fatalf("HTTP %d %s, want HTTP %d %s", response.Code, response.Body.String(), status, code)
	}
}

func assertFailedMapJob(t *testing.T, job maps.ImportJob, code string) {
	t.Helper()
	if job.Error == nil || *job.Error != code || job.Map != nil {
		t.Fatalf("failed job = %+v, want error %s and no map", job, code)
	}
}

func assertMapFileAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected no map files at %s, stat returned %v", path, err)
	}
}
