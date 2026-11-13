package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"
)

var (
	errNotFoundOrPrivate = errors.New("image not found or is private")
)

type authResponse struct {
	Token string `json:"token"`
}

type Manifest struct {
	SchemaVersion int    `json:"schemaVersion"`
	MediaType     string `json:"mediaType"`

	Config struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
		Size      int64  `json:"size"`
	} `json:"config"`

	Layers []struct {
		MediaType string `json:"mediaType"`
		Digest    string `json:"digest"`
		Size      int64  `json:"size"`
	} `json:"layers"`

	Manifests []struct {
		Digest   string `json:"digest"`
		Platform struct {
			Architecture string `json:"architecture"`
			OS           string `json:"os"`
		} `json:"platform"`
	} `json:"manifests"`
}

type Config struct {
	Architecture string `json:"architecture"`
	Config       struct {
		Entrypoint []string `json:"Entrypoint"`
		Cmd        []string `json:"Cmd"`
		Env        []string `json:"Env"`
		WorkingDir string   `json:"WorkingDir"`
		User       string   `json:"User"`
	} `json:"config"`
	Created time.Time `json:"created"`
	History []struct {
		Comment    string    `json:"comment"`
		Created    time.Time `json:"created"`
		CreatedBy  string    `json:"created_by"`
		EmptyLayer bool      `json:"empty_layer,omitempty"`
	} `json:"history"`
	Os     string `json:"os"`
	Rootfs struct {
		DiffIDs []string `json:"diff_ids"`
		Type    string   `json:"type"`
	} `json:"rootfs"`
}

// Digest returns the content address of b: "sha256:<hex>".
func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

type Client struct {
	httpClient  *http.Client
	registryURL string
	token       string
	repository  string
}

func NewClient(ref Reference) (*Client, error) {
	c := &Client{
		httpClient:  &http.Client{},
		registryURL: apiURL(ref.Registry),
		repository:  ref.Repository,
	}

	if err := c.authenticate(); err != nil {
		return nil, fmt.Errorf("failed to authenticate: %w", err)
	}
	return c, nil
}

func apiURL(registry string) string {
	switch registry {
	case "docker.io", "index.docker.io":
		return "https://registry-1.docker.io/v2/"
	default:
		return "https://" + registry + "/v2/"
	}
}

func parseAuthChallenge(header string) (realm, service string) {
	header = strings.TrimPrefix(header, "Bearer ")
	parts := strings.Split(header, ",")

	for _, part := range parts {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "realm=") {
			realm = strings.Trim(strings.TrimPrefix(part, "realm="), `"`)
		} else if strings.HasPrefix(part, "service=") {
			service = strings.Trim(strings.TrimPrefix(part, "service="), `"`)
		}
	}
	return realm, service
}

func (c *Client) newRequest(method, endpoint string) (*http.Request, error) {
	req, err := http.NewRequest(method, c.registryURL+c.repository+endpoint, nil)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	return req, nil
}

func (c *Client) authenticate() error {
	pingURL := c.registryURL
	pingResp, err := c.httpClient.Get(pingURL)
	if err != nil {
		return err
	}
	defer pingResp.Body.Close()

	if pingResp.StatusCode == http.StatusOK {
		return nil
	}

	if pingResp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("unexpected status from registry ping: %d", pingResp.StatusCode)
	}

	authHeader := pingResp.Header.Get("Www-Authenticate")
	if authHeader == "" {
		return errors.New("registry returned 401 but no Www-Authenticate header")
	}

	realm, service := parseAuthChallenge(authHeader)
	if realm == "" {
		return errors.New("could not find 'realm' in Www-Authenticate header")
	}

	scope := fmt.Sprintf("repository:%s:pull", c.repository)

	tokenURL := fmt.Sprintf("%s?service=%s&scope=%s", realm, service, scope)

	tokenResp, err := c.httpClient.Get(tokenURL)
	if err != nil {
		return err
	}
	defer tokenResp.Body.Close()

	if tokenResp.StatusCode != http.StatusOK {
		return fmt.Errorf("auth service returned status: %d", tokenResp.StatusCode)
	}

	var authResp authResponse
	if err := json.NewDecoder(tokenResp.Body).Decode(&authResp); err != nil {
		return err
	}

	c.token = authResp.Token
	return nil
}

type ManifestResult struct {
	Manifest *Manifest
	RawBytes []byte
	Digest   string
}

// Manifest retrieves the manifest for a tag or digest. Auto-resolves multi-arch.
func (c *Client) Manifest(reference string) (*ManifestResult, error) {
	req, err := c.newRequest("GET", "/manifests/"+reference)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", strings.Join([]string{
		"application/vnd.docker.distribution.manifest.v2+json",
		"application/vnd.docker.distribution.manifest.list.v2+json",
		"application/vnd.oci.image.manifest.v1+json",
		"application/vnd.oci.image.index.v1+json",
	}, ", "))

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return nil, errNotFoundOrPrivate
		default:
			return nil, fmt.Errorf("registry returned status: %d", resp.StatusCode)
		}
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var manifest Manifest
	if err := json.Unmarshal(bodyBytes, &manifest); err != nil {
		return nil, err
	}

	// handle manifest lists (multi-arch indexes)
	if len(manifest.Manifests) > 0 {
		for _, m := range manifest.Manifests {
			if m.Platform.Architecture == runtime.GOARCH && m.Platform.OS == runtime.GOOS {
				return c.Manifest(m.Digest)
			}
		}
		return nil, fmt.Errorf("could not find image version for OS:%s ARCH:%s",
			runtime.GOOS, runtime.GOARCH)
	}

	digestHex := Digest(bodyBytes)

	if strings.HasPrefix(reference, "sha256:") && digestHex != reference {
		return nil, fmt.Errorf("manifest digest doesn't match")
	}

	return &ManifestResult{
		Manifest: &manifest,
		RawBytes: bodyBytes,
		Digest:   digestHex,
	}, nil
}

func (c *Client) Config(digest string, size int64) (*Config, []byte, error) {
	req, err := c.newRequest("GET", "/blobs/"+digest)
	if err != nil {
		return nil, nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("failed to fetch config blob, status: %d", resp.StatusCode)
	}

	buf, err := io.ReadAll(io.LimitReader(resp.Body, size))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read response body: %w", err)
	}

	if int64(len(buf)) != size {
		return nil, nil, fmt.Errorf("size mismatch: expected %d bytes, got %d", size, len(buf))
	}

	if Digest(buf) != digest {
		return nil, nil, fmt.Errorf("config digest don't match")
	}

	var conf Config
	if err := json.Unmarshal(buf, &conf); err != nil {
		return nil, nil, fmt.Errorf("failed to unmarshal json: %w", err)
	}

	return &conf, buf, nil
}

func (c *Client) Blob(digest string, expectedSize int64, dest io.Writer) error {
	req, err := c.newRequest("GET", "/blobs/"+digest)
	if err != nil {
		return err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to fetch layer blob, status: %d", resp.StatusCode)
	}

	hash := sha256.New()

	written, err := io.Copy(io.MultiWriter(dest, hash), resp.Body)
	if err != nil {
		return err
	}

	if expectedSize > 0 && written != expectedSize {
		return fmt.Errorf("size mismatch for %s: expected %d, got %d",
			digest, expectedSize, written)
	}

	sha256Bytes := hash.Sum(nil)
	calculatedDigest := hex.EncodeToString(sha256Bytes)

	if strings.TrimPrefix(digest, "sha256:") != calculatedDigest {
		return fmt.Errorf("layer digest doesn't match")
	}

	return nil
}
