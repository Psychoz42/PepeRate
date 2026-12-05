package httpapi

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"peperate/internal/maps"
	"peperate/internal/points"
)

const pointListPath = "/api/v1/worlds/mp1/points"

type pointTest struct {
	profileTest
	photos   string
	admin    *http.Cookie
	owner    *http.Cookie
	coauthor *http.Cookie
	stranger *http.Cookie
	noRole   *http.Cookie
}

func newPointTest(t *testing.T) pointTest {
	t.Helper()
	fixture := newProfileTest(t)
	t.Setenv("DISCORD_ADMIN_USER_IDS", "501")
	dir := t.TempDir()
	fixture.handler = newHandler(fixture.db, dir, maps.NewImports(fixture.db))
	fixture.account("501", "site.admin", "absent")
	fixture.account("502", "original.author", "confirmed")
	fixture.account("503", "real.coauthor", "confirmed")
	fixture.account("504", "same.minecraft.nick", "confirmed")
	fixture.account("505", "outside.guild", "absent")
	_, err := fixture.db.Exec(t.Context(), `
		INSERT INTO player_profiles(discord_user_id, minecraft_username)
		VALUES ('502','First_Builder'), ('503','Same_Nick'), ('504','Same_Nick')
	`)
	if err != nil {
		t.Fatal(err)
	}
	return pointTest{fixture, dir, fixture.session("501"), fixture.session("502"), fixture.session("503"), fixture.session("504"), fixture.session("505")}
}

func (test pointTest) upload(path, origin string, cookie *http.Cookie, data string, files ...[]byte) *httptest.ResponseRecorder {
	test.t.Helper()
	body := new(bytes.Buffer)
	writer := multipart.NewWriter(body)
	if err := writer.WriteField("data", data); err != nil {
		test.t.Fatal(err)
	}
	for _, file := range files {
		part, err := writer.CreateFormFile("photos", "test.png")
		if err != nil {
			test.t.Fatal(err)
		}
		if _, err := part.Write(file); err != nil {
			test.t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		test.t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, profileTestOrigin+path, body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Origin", origin)
	if cookie != nil {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	test.handler.ServeHTTP(response, request)
	return response
}

func (test pointTest) create(path string, cookie *http.Cookie, data string, files ...[]byte) points.SubmissionResult {
	test.t.Helper()
	response := test.upload(path, profileTestOrigin, cookie, data, files...)
	if response.Code != http.StatusCreated {
		test.t.Fatalf("POST %s = %d, want 201; body: %s", path, response.Code, response.Body.String())
	}
	var result points.SubmissionResult
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		test.t.Fatal(err)
	}
	return result
}

func (test pointTest) get(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	return test.request(http.MethodGet, path, "", "", cookie)
}

func (test pointTest) decide(id, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	return test.request(http.MethodPost, adminPointPath+"/point-submissions/"+id+"/decision", profileTestOrigin, body, cookie)
}

func (test pointTest) publicPhotoURL(id string) string {
	test.t.Helper()
	var url string
	err := test.db.QueryRow(test.t.Context(), "SELECT url FROM point_submission_photos WHERE submission_id=$1 AND position=0", id).Scan(&url)
	if err != nil {
		test.t.Fatal(err)
	}
	return url
}

func pointTestPhoto(t *testing.T, c color.Color) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, 2, 2))
	picture.Set(0, 0, c)
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, picture); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestPointSubmissionPublicationAndPrivatePhotos(t *testing.T) {
	test := newPointTest(t)
	const data = `{"worldId":"mp1","x":-4,"z":0,"kind":"build","name":"Совместный проект","description":"На берегу","authorIds":["503"],"consent":true,"requestId":"submit-test-new-project"}`
	photo := pointTestPhoto(t, color.White)
	for _, check := range []struct {
		cookie *http.Cookie
		origin string
		status int
	}{
		{nil, profileTestOrigin, http.StatusUnauthorized},
		{test.noRole, profileTestOrigin, http.StatusForbidden},
		{test.admin, profileTestOrigin, http.StatusForbidden},
		{test.owner, "https://another.example", http.StatusForbidden},
	} {
		assertStatus(t, test.upload(submissionPath, check.origin, check.cookie, data, photo), check.status)
	}
	assertStatus(t, test.upload(submissionPath, profileTestOrigin, test.owner, data, []byte("not an image")), http.StatusBadRequest)
	assertStatus(t, test.upload(submissionPath, profileTestOrigin, test.owner, strings.Replace(data, "true", "false", 1), photo), http.StatusBadRequest)

	created := test.create(submissionPath, test.owner, data, photo)
	duplicate := test.create(submissionPath, test.owner, data, photo)
	if created != duplicate || created.PointID != nil || created.Status != "pending" {
		t.Fatalf("replayed submission: %+v, original: %+v", duplicate, created)
	}
	files, err := os.ReadDir(test.photos)
	if err != nil || len(files) != 1 {
		t.Fatalf("one successful attachment should remain, files: %v, error: %v", len(files), err)
	}
	if response := test.get(pointListPath, nil); strings.Contains(response.Body.String(), "Совместный проект") {
		t.Fatal("pending point visible in public list")
	}

	draftPath := submissionPath + "/" + created.ID
	draft := readTestJSON[points.SubmissionDetail](t, test.get(draftPath, test.owner))
	if len(draft.Authors) != 2 || draft.Authors[0].DiscordID != "502" || draft.Authors[1].DiscordID != "503" ||
		draft.Authors[1].Name != "Same_Nick" || len(draft.Photos) != 1 {
		t.Fatalf("draft did not resolve the selected Discord profile: %+v", draft)
	}
	privateURL := draft.Photos[0].URL
	publicURL := test.publicPhotoURL(created.ID)
	assertStatus(t, test.get(draftPath, test.admin), http.StatusOK)
	assertStatus(t, test.get(draftPath, test.stranger), http.StatusNotFound)
	assertStatus(t, test.get(privateURL, nil), http.StatusUnauthorized)
	assertStatus(t, test.get(privateURL, test.coauthor), http.StatusNotFound)
	private := test.get(privateURL, test.admin)
	assertStatus(t, private, http.StatusOK)
	if private.Header().Get("Content-Type") != "image/png" || private.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("private photograph response must be an uncached raster image")
	}
	assertStatus(t, test.get(publicURL, nil), http.StatusNotFound)
	assertStatus(t, test.get(adminPointPath+"/point-submissions", test.owner), http.StatusForbidden)
	assertStatus(t, test.decide(created.ID, `{"decision":"approve"}`, test.owner), http.StatusForbidden)

	decisions := make(chan *httptest.ResponseRecorder, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			decisions <- test.decide(created.ID, `{"decision":"approve"}`, test.admin)
		}()
	}
	close(start)
	approved := readTestJSON[points.SubmissionResult](t, <-decisions)
	again := readTestJSON[points.SubmissionResult](t, <-decisions)
	if approved.PointID == nil || again.PointID == nil || approved.Status != "approved" || *approved.PointID != *again.PointID {
		t.Fatalf("approval replay failed: %+v, %+v", approved, again)
	}
	card := readTestJSON[struct{ Point points.Detail }](t, test.get(pointListPath+"/"+*approved.PointID, nil)).Point
	if card.Name != "Совместный проект" || card.X != -4 || len(card.Authors) != 2 || len(card.Photos) != 1 || card.Photos[0].URL != publicURL {
		t.Fatalf("wrong published card: %+v", card)
	}
	assertStatus(t, test.get(publicURL, nil), http.StatusOK)
	assertStatus(t, test.get(privateURL, nil), http.StatusUnauthorized)

	rejectData := strings.ReplaceAll(data, "Совместный проект", "Отклонённый проект")
	rejectData = strings.ReplaceAll(rejectData, "submit-test-new-project", "submit-test-rejected-project")
	pending := test.create(submissionPath, test.owner, rejectData, photo)
	declined := readTestJSON[points.SubmissionResult](t, test.decide(pending.ID, `{"decision":"reject","reason":"Нет согласия"}`, test.admin))
	if declined.PointID != nil || declined.Status != "rejected" {
		t.Fatalf("rejected creation unexpectedly published: %+v", declined)
	}
	assertStatus(t, test.get(test.publicPhotoURL(pending.ID), nil), http.StatusNotFound)
	if response := test.get(pointListPath, nil); strings.Contains(response.Body.String(), "Отклонённый проект") {
		t.Fatal("rejected point visible in public list")
	}
}

func TestPointRevisionsPreservePublishedDataUntilApproved(t *testing.T) {
	test := newPointTest(t)
	const direct = `{"worldId":"mp1","x":-4,"z":0,"kind":"build","name":"Первая версия","authorIds":["502","503"],"consent":true}`
	assertStatus(t, test.upload(adminPointPath+"/points", profileTestOrigin, test.owner, direct), http.StatusForbidden)
	created := test.create(adminPointPath+"/points", test.admin, direct, pointTestPhoto(t, color.White))
	pointID := *created.PointID
	oldURL := test.publicPhotoURL(created.ID)
	pointPath := pointListPath + "/" + pointID
	_, err := test.db.Exec(t.Context(), "INSERT INTO point_reviews(id, point_id, rating, published_at) VALUES ('old-review',$1,5,now())", pointID)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, test.get(pointPath+"/edit", test.owner), http.StatusOK)
	assertStatus(t, test.get(pointPath+"/edit", test.coauthor), http.StatusOK)
	assertStatus(t, test.get(pointPath+"/edit", test.stranger), http.StatusForbidden)
	assertStatus(t, test.get(pointPath+"/edit", test.noRole), http.StatusForbidden)

	data := `{"worldId":"mp2","x":23,"z":-10,"kind":"build","name":"Вторая версия","authorIds":["502","503"],"pointId":"` + pointID + `","revision":1}`
	assertStatus(t, test.upload(submissionPath, profileTestOrigin, test.stranger, data), http.StatusForbidden)
	revision := test.create(submissionPath, test.coauthor, data, pointTestPhoto(t, color.Black))
	other := test.create(submissionPath, test.owner, strings.Replace(data, "Вторая версия", "Другая правка", 1))
	newURL := test.publicPhotoURL(revision.ID)

	old := readTestJSON[struct{ Point points.Detail }](t, test.get(pointPath, nil)).Point
	if old.Name != "Первая версия" || len(old.Photos) != 1 || old.Photos[0].URL != oldURL {
		t.Fatalf("pending revision affected the public card: %+v", old)
	}
	assertStatus(t, test.get(oldURL, nil), http.StatusOK)
	assertStatus(t, test.get(newURL, nil), http.StatusNotFound)
	assertStatus(t, test.get(submissionPath+"/"+revision.ID+"/photos/0", test.coauthor), http.StatusOK)
	assertStatus(t, test.get(submissionPath+"/"+revision.ID+"/photos/0", test.stranger), http.StatusNotFound)

	assertStatus(t, test.decide(revision.ID, `{"decision":"approve"}`, test.admin), http.StatusOK)
	assertStatus(t, test.decide(other.ID, `{"decision":"approve"}`, test.admin), http.StatusConflict)
	assertStatus(t, test.decide(other.ID, `{"decision":"reject","reason":"Устаревшая версия"}`, test.admin), http.StatusOK)
	assertStatus(t, test.decide(other.ID, `{"decision":"approve"}`, test.admin), http.StatusConflict)
	rejected := readTestJSON[points.SubmissionDetail](t, test.get(submissionPath+"/"+other.ID, test.owner))
	if rejected.Status != "rejected" || rejected.RejectionReason != "Устаревшая версия" {
		t.Fatalf("requester did not receive the rejection: %+v", rejected)
	}
	assertStatus(t, test.get(pointPath, nil), http.StatusNotFound)
	assertStatus(t, test.get(oldURL, nil), http.StatusNotFound)
	assertStatus(t, test.get(newURL, nil), http.StatusOK)
	newPath := "/api/v1/worlds/mp2/points/" + pointID
	detail := readTestJSON[struct{ Point points.Detail }](t, test.get(newPath, nil)).Point
	if detail.Name != "Вторая версия" || detail.X != 23 || detail.Z != -10 || detail.Rating.Count != 1 ||
		len(detail.Photos) != 1 || detail.Photos[0].URL != newURL {
		t.Fatalf("published revision lost data or has wrong content: %+v", detail)
	}
	edit := readTestJSON[points.EditSnapshot](t, test.get(newPath+"/edit", test.owner))
	if edit.Revision != 2 {
		t.Fatalf("revision = %d, want 2", edit.Revision)
	}
}

func TestAdminEditsLegacyPublicSpaceWithoutPlayerRole(t *testing.T) {
	test := newPointTest(t)
	_, err := test.db.Exec(t.Context(), `
		INSERT INTO points (id, world_id, x, z, kind, name, published_at)
		VALUES ('legacy','mp1',1,2,'public_space','Старое место',now());
		INSERT INTO point_photos(point_id, position, url, alt) VALUES ('legacy',4,'/public/demo/legacy.webp','Старая подпись');
		INSERT INTO point_authors(point_id, position, display_name) VALUES ('legacy',1,'LegacyAuthor')
	`)
	if err != nil {
		t.Fatal(err)
	}
	edit := readTestJSON[points.EditSnapshot](t, test.get(pointListPath+"/legacy/edit", test.admin))
	if len(edit.Photos) != 1 || edit.Photos[0].Position != 4 {
		t.Fatalf("edit snapshot lost legacy photo position: %+v", edit)
	}
	const data = `{"worldId":"mp1","x":1,"z":2,"kind":"public_space","name":"Новое название","keepPhotos":[4],"pointId":"legacy","revision":1}`
	saved := test.create(submissionPath, test.admin, data)
	assertStatus(t, test.decide(saved.ID, `{"decision":"approve"}`, test.admin), http.StatusOK)
	card := readTestJSON[struct{ Point points.Detail }](t, test.get(pointListPath+"/legacy", nil)).Point
	if card.Name != "Новое название" || len(card.Photos) != 1 || card.Photos[0].URL != "/public/demo/legacy.webp" ||
		len(card.Authors) != 1 || card.Authors[0].Name != "LegacyAuthor" {
		t.Fatalf("editing a legacy card lost its contents: %+v", card)
	}
}
