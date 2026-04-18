package githubapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

type Client struct {
	appID      string
	privateKey *rsa.PrivateKey
	httpClient *http.Client
}

func New(appID, privateKeyPath string) (*Client, error) {
	data, err := os.ReadFile(privateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("read private key %q: %w", privateKeyPath, err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("private key: not a valid PEM file")
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse PKCS1: %w", err)
		}
	case "PRIVATE KEY":
		k, e := x509.ParsePKCS8PrivateKey(block.Bytes)
		if e != nil {
			return nil, fmt.Errorf("parse PKCS8: %w", e)
		}
		var ok bool
		key, ok = k.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("private key: not RSA")
		}
	default:
		return nil, fmt.Errorf("unsupported PEM type %q", block.Type)
	}
	return &Client{
		appID:      appID,
		privateKey: key,
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}, nil
}

func (c *Client) appJWT() (string, error) {
	now := time.Now().Unix()
	headerJSON, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	payloadJSON, _ := json.Marshal(map[string]any{
		"iat": now - 60,
		"exp": now + 540,
		"iss": c.appID,
	})
	signingInput := b64url(headerJSON) + "." + b64url(payloadJSON)
	hash := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.privateKey, crypto.SHA256, hash[:])
	if err != nil {
		return "", fmt.Errorf("sign jwt: %w", err)
	}
	return signingInput + "." + b64url(sig), nil
}

func b64url(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

func (c *Client) InstallationToken(ctx context.Context, installationID int64) (string, error) {
	jwt, err := c.appJWT()
	if err != nil {
		return "", err
	}
	url := fmt.Sprintf("https://api.github.com/app/installations/%d/access_tokens", installationID)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("installation token request: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("installation token: %d %s", resp.StatusCode, string(body))
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("decode installation token: %w", err)
	}
	return out.Token, nil
}

type JITConfigRequest struct {
	Name          string   `json:"name"`
	RunnerGroupID int      `json:"runner_group_id"`
	Labels        []string `json:"labels"`
	WorkFolder    string   `json:"work_folder,omitempty"`
}

type JITConfigResponse struct {
	EncodedJITConfig string `json:"encoded_jit_config"`
	Runner           struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"runner"`
}

// RegistrationToken is the short-lived (~1h) token used when registering a
// self-hosted runner via `config.sh --token`. Used by warm-pool members whose
// runner name isn't known at job-dispatch time (so JIT isn't an option).
type RegistrationToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// RepoRegistrationToken mints a registration token scoped to repoFullName.
func (c *Client) RepoRegistrationToken(ctx context.Context, installationID int64, repoFullName string) (*RegistrationToken, error) {
	tok, err := c.InstallationToken(ctx, installationID)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("https://api.github.com/repos/%s/actions/runners/registration-token", repoFullName)
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	httpReq.Header.Set("Authorization", "Bearer "+tok)
	httpReq.Header.Set("Accept", "application/vnd.github+json")
	httpReq.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("registration token request: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("registration token: %d %s", resp.StatusCode, string(body))
	}
	var out RegistrationToken
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode registration token: %w", err)
	}
	return &out, nil
}

// DeleteRepoRunner removes a runner from GitHub's repo scope. 404 treated as
// success for idempotency (caller may retry after a partial failure).
func (c *Client) DeleteRepoRunner(ctx context.Context, installationID int64, repoFullName string, runnerID int64) error {
	tok, err := c.InstallationToken(ctx, installationID)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("https://api.github.com/repos/%s/actions/runners/%d", repoFullName, runnerID)
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodDelete, url, nil)
	httpReq.Header.Set("Authorization", "Bearer "+tok)
	httpReq.Header.Set("Accept", "application/vnd.github+json")
	httpReq.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("delete runner request: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusNotFound:
		return nil
	default:
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("delete runner: %d %s", resp.StatusCode, string(body))
	}
}

// RepoJITConfig mints a JIT runner config scoped to repoFullName ("owner/repo").
func (c *Client) RepoJITConfig(ctx context.Context, installationID int64, repoFullName string, req JITConfigRequest) (*JITConfigResponse, error) {
	tok, err := c.InstallationToken(ctx, installationID)
	if err != nil {
		return nil, err
	}
	bodyBytes, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("https://api.github.com/repos/%s/actions/runners/generate-jitconfig", repoFullName)
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	httpReq.Header.Set("Authorization", "Bearer "+tok)
	httpReq.Header.Set("Accept", "application/vnd.github+json")
	httpReq.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("jit config request: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("jit config: %d %s", resp.StatusCode, string(body))
	}
	var out JITConfigResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode jit config: %w", err)
	}
	return &out, nil
}
