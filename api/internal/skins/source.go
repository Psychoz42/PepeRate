package skins

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	profileLookupURL  = "https://api.minecraftservices.com/minecraft/profile/lookup/name/"
	sessionProfileURL = "https://sessionserver.mojang.com/session/minecraft/profile/"
	textureHost       = "textures.minecraft.net"
	texturePath       = "/texture/"
	maxJSONBytes      = 64 << 10
	maxPNGBytes       = 256 << 10
)

var (
	profileIDPattern = regexp.MustCompile(`^[a-fA-F0-9]{32}$`)
	textureIDPattern = regexp.MustCompile(`^[a-fA-F0-9]{1,64}$`)
	errNoSkin        = errors.New("Minecraft skin not found")
)

func fetchAvatar(ctx context.Context, client *http.Client, username string) ([]byte, error) {
	var lookup struct {
		ID string `json:"id"`
	}
	if err := getJSON(ctx, client, profileLookupURL+username, &lookup); err != nil {
		return nil, err
	}
	if !profileIDPattern.MatchString(lookup.ID) {
		return nil, errors.New("invalid Minecraft profile ID")
	}

	var profile struct {
		ID         string `json:"id"`
		Properties []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"properties"`
	}
	if err := getJSON(ctx, client, sessionProfileURL+lookup.ID, &profile); err != nil {
		return nil, err
	}
	if !strings.EqualFold(profile.ID, lookup.ID) {
		return nil, errors.New("Minecraft session profile ID does not match lookup")
	}

	for _, prop := range profile.Properties {
		if prop.Name != "textures" {
			continue
		}
		endpoint, err := skinEndpoint(prop.Value)
		if err != nil {
			return nil, err
		}
		raw, err := get(ctx, client, endpoint, maxPNGBytes)
		if err != nil {
			return nil, fmt.Errorf("download Minecraft skin: %w", err)
		}
		return renderFace(raw)
	}
	return nil, errNoSkin
}

func skinEndpoint(property string) (string, error) {
	payload, err := base64.StdEncoding.DecodeString(property)
	if err != nil {
		return "", err
	}
	var data struct {
		Textures map[string]struct {
			URL string `json:"url"`
		} `json:"textures"`
	}
	if err := json.Unmarshal(payload, &data); err != nil {
		return "", err
	}
	skin, exists := data.Textures["SKIN"]
	if !exists {
		return "", errNoSkin
	}

	source, err := url.Parse(skin.URL)
	if err != nil || (source.Scheme != "https" && source.Scheme != "http") ||
		source.Host != textureHost || source.User != nil || source.RawPath != "" ||
		source.ForceQuery || source.RawQuery != "" || source.Fragment != "" {
		return "", errors.New("invalid Minecraft skin URL")
	}
	id, ok := strings.CutPrefix(source.Path, texturePath)
	if !ok || !textureIDPattern.MatchString(id) {
		return "", errors.New("invalid Minecraft skin texture ID")
	}
	// Legacy properties may still advertise HTTP. Always fetch over HTTPS.
	return "https://" + textureHost + texturePath + id, nil
}

func getJSON(ctx context.Context, client *http.Client, endpoint string, target any) error {
	body, err := get(ctx, client, endpoint, maxJSONBytes)
	if err != nil {
		var status statusError
		if errors.As(err, &status) && (status == http.StatusNotFound || status == http.StatusNoContent) {
			return errNoSkin
		}
		return err
	}
	return json.Unmarshal(body, target)
}

type statusError int

func (s statusError) Error() string {
	return fmt.Sprintf("Minecraft service returned HTTP %d", s)
}

func get(ctx context.Context, client *http.Client, endpoint string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return nil, errors.New("Minecraft service response is too large")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, errors.New("Minecraft service response is too large")
	}
	return body, nil
}
