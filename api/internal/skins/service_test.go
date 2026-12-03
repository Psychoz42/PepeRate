package skins

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net/http"
	"testing"
	"time"
)

const (
	testUUID    = "0123456789abcdef0123456789abcdef"
	testTexture = "abc123"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestAvatarCachesSuccessfulLookupAndPreservesItDuringOutage(t *testing.T) {
	now := time.Now()
	skin := testSkin(t, 64)
	profile := testSessionProfile("http://" + textureHost + texturePath + testTexture)
	requests := 0
	status := http.StatusOK
	service := newService(&http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		requests++
		switch req.URL.String() {
		case profileLookupURL + "player_1":
			return testResponse(status, []byte(`{"id":"`+testUUID+`"}`)), nil
		case sessionProfileURL + testUUID:
			return testResponse(http.StatusOK, profile), nil
		case "https://" + textureHost + texturePath + testTexture:
			return testResponse(http.StatusOK, skin), nil
		default:
			t.Errorf("unexpected upstream URL %s", req.URL)
			return testResponse(http.StatusNotFound, nil), nil
		}
	})}, func() time.Time { return now })

	first := getAvatar(t, service, "  Player_1 ")
	if first.Fallback || requests != 3 {
		t.Fatalf("fallback = %v, upstream requests = %d, want avatar after 3 requests", first.Fallback, requests)
	}
	expected := bytes.Clone(first.PNG)
	first.PNG[0] = 0
	if cached := getAvatar(t, service, "PLAYER_1"); cached.Fallback || !bytes.Equal(cached.PNG, expected) || requests != 3 {
		t.Fatalf("case-insensitive lookup missed or corrupted cache, requests = %d", requests)
	}

	status = http.StatusTooManyRequests
	now = now.Add(freshDuration)
	if stale := getAvatar(t, service, "player_1"); stale.Fallback || !bytes.Equal(stale.PNG, expected) || requests != 4 {
		t.Fatalf("temporary outage discarded cached face, requests = %d", requests)
	}
	if stale := getAvatar(t, service, "player_1"); stale.Fallback || requests != 4 {
		t.Fatalf("temporary outage was not cached, requests = %d", requests)
	}

	now = now.Add(staleDuration - freshDuration)
	fallback := getAvatar(t, service, "player_1")
	if !fallback.Fallback || requests != 5 {
		t.Fatalf("fallback = %v, upstream requests = %d, want placeholder after stale entry expired", fallback.Fallback, requests)
	}
	decoded, err := png.Decode(bytes.NewReader(fallback.PNG))
	if err != nil || decoded.Bounds() != faceBounds {
		t.Fatalf("invalid placeholder: %v", err)
	}
}

func TestAvatarCachesMissingSkin(t *testing.T) {
	for _, testCase := range []struct {
		name        string
		status      int
		sessionBody []byte
		requests    int
	}{
		{name: "unknown username", status: http.StatusNotFound, requests: 1},
		{name: "empty profile", status: http.StatusNoContent, requests: 1},
		{name: "no custom texture", status: http.StatusOK, sessionBody: testSessionProfile(""), requests: 2},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			now := time.Now()
			requests := 0
			service := newService(&http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
				requests++
				if req.URL.String() == sessionProfileURL+testUUID {
					return testResponse(http.StatusOK, testCase.sessionBody), nil
				}
				return testResponse(testCase.status, []byte(`{"id":"`+testUUID+`"}`)), nil
			})}, func() time.Time { return now })
			if avatar := getAvatar(t, service, "player_1"); !avatar.Fallback || requests != testCase.requests {
				t.Fatalf("fallback = %v, requests = %d, want missing skin after %d requests", avatar.Fallback, requests, testCase.requests)
			}
			now = now.Add(missingDuration - time.Second)
			if avatar := getAvatar(t, service, "Player_1"); !avatar.Fallback || requests != testCase.requests {
				t.Fatalf("fallback = %v, requests = %d, want cached missing skin", avatar.Fallback, requests)
			}
			now = now.Add(time.Second)
			if avatar := getAvatar(t, service, "Player_1"); !avatar.Fallback || requests != 2*testCase.requests {
				t.Fatalf("fallback = %v, requests = %d, want lookup after expiry", avatar.Fallback, requests)
			}
		})
	}
}

func TestAvatarRejectsInvalidNameAndRedirect(t *testing.T) {
	service := NewService()
	requests := 0
	service.client.Transport = testTransport(func(req *http.Request) (*http.Response, error) {
		requests++
		response := testResponse(http.StatusFound, nil)
		response.Header.Set("Location", "https://example.test/other")
		return response, nil
	})
	if _, err := service.Avatar(context.Background(), "abc/def"); !errors.Is(err, ErrInvalidUsername) || requests != 0 {
		t.Fatalf("invalid avatar name returned %v after %d requests", err, requests)
	}
	if avatar := getAvatar(t, service, "Player_1"); !avatar.Fallback || requests != 1 {
		t.Fatalf("fallback = %v, requests = %d, want placeholder and no redirect", avatar.Fallback, requests)
	}
}

func TestAvatarRejectsInvalidSkinURLOrResponse(t *testing.T) {
	for _, endpoint := range []string{
		"https://example.test/texture/abc123",
		"https://textures.minecraft.net@localhost/texture/abc123",
		"https://textures.minecraft.net:443/texture/abc123",
		"https://textures.minecraft.net/texture/%61bc123",
		"https://textures.minecraft.net/texture/../abc123",
		"https://textures.minecraft.net/texture/abc123?x=y",
	} {
		t.Run(endpoint, func(t *testing.T) {
			requests := 0
			service := newService(&http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
				requests++
				switch req.URL.String() {
				case profileLookupURL + "player_1":
					return testResponse(http.StatusOK, []byte(`{"id":"`+testUUID+`"}`)), nil
				case sessionProfileURL + testUUID:
					return testResponse(http.StatusOK, testSessionProfile(endpoint)), nil
				default:
					t.Errorf("unexpected upstream URL %s", req.URL)
					return testResponse(http.StatusNotFound, nil), nil
				}
			})}, time.Now)
			if avatar := getAvatar(t, service, "Player_1"); !avatar.Fallback || requests != 2 {
				t.Fatalf("fallback = %v, requests = %d, want rejected texture URL", avatar.Fallback, requests)
			}
		})
	}
	t.Run("oversized response without Content-Length", func(t *testing.T) {
		service := newService(&http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != profileLookupURL+"player_1" {
				t.Errorf("unexpected upstream URL %s", req.URL)
			}
			response := testResponse(http.StatusOK, bytes.Repeat([]byte(" "), maxJSONBytes+1))
			response.ContentLength = -1
			return response, nil
		})}, time.Now)
		if avatar := getAvatar(t, service, "Player_1"); !avatar.Fallback {
			t.Fatal("oversized response did not return a placeholder")
		}
	})
}

func TestAvatarSharesInFlightLookupAcrossCanceledWaiters(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	defer close(release)
	service := newService(&http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		started <- struct{}{}
		select {
		case <-release:
			return testResponse(http.StatusNotFound, nil), nil
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	})}, time.Now)

	ctx, cancel := context.WithCancel(context.Background())
	outcome := make(chan error, 1)
	go func() {
		_, err := service.Avatar(ctx, "Player_1")
		outcome <- err
	}()
	<-started
	_, first := service.getOrStart("player_1")
	cancel()
	if err := <-outcome; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter returned %v", err)
	}
	_, second := service.getOrStart("player_1")
	if first == nil || first != second {
		t.Fatal("lookups for the same username did not share the pending request")
	}
}

func getAvatar(t *testing.T, service *Service, name string) Avatar {
	t.Helper()
	avatar, err := service.Avatar(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return avatar
}

func testResponse(status int, body []byte) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Header:        make(http.Header),
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func testSessionProfile(endpoint string) []byte {
	textures := `{}`
	if endpoint != "" {
		encodedURL, _ := json.Marshal(endpoint)
		textures = `{"SKIN":{"url":` + string(encodedURL) + `}}`
	}
	value := base64.StdEncoding.EncodeToString([]byte(`{"textures":` + textures + `}`))
	return []byte(`{"id":"` + testUUID + `","properties":[{"name":"textures","value":"` + value + `"}]}`)
}
