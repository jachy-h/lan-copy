package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type instanceClient struct {
	base   string
	client *http.Client
}

type transferCounts struct {
	Uploads   int `json:"uploads"`
	Downloads int `json:"downloads"`
}

type apiError struct {
	status               int
	message              string
	requiresConfirmation bool
	counts               transferCounts
}

func (e *apiError) Error() string { return e.message }

type appInfo struct {
	Version   string `json:"version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	RestartID string `json:"restartID"`
}

func instanceURL(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" || port == "0" {
		return "", fmt.Errorf("无效的监听地址 %q，请使用 -listen 主机:端口", listen)
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return (&url.URL{Scheme: "http", Host: net.JoinHostPort(host, port)}).String(), nil
}

func newInstanceClient(listen string) (*instanceClient, error) {
	base, err := instanceURL(listen)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{Proxy: nil}
	return &instanceClient{
		base: base,
		client: &http.Client{
			Transport: transport,
			Timeout:   2 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (c *instanceClient) close() { c.client.CloseIdleConnections() }

func (c *instanceClient) probe(ctx context.Context) (bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/healthz", nil)
	if err != nil {
		return false, err
	}
	response, err := c.client.Do(request)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64))
	return response.StatusCode == http.StatusOK && response.Header.Get("X-Lan-Copy-Service") == "lan-copy" && strings.TrimSpace(string(body)) == "ok", nil
}

func (c *instanceClient) info(ctx context.Context) (appInfo, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/app", nil)
	if err != nil {
		return appInfo{}, err
	}
	response, err := c.client.Do(request)
	if err != nil {
		return appInfo{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return appInfo{}, decodeError(response)
	}
	var info appInfo
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&info); err != nil {
		return appInfo{}, err
	}
	return info, nil
}

func (c *instanceClient) shutdown(ctx context.Context, force bool) (transferCounts, error) {
	body := map[string]any{}
	if force {
		body["confirmation"] = "强制关闭"
	}
	return c.postAction(ctx, "/api/shutdown", "shutdown", body)
}

func (c *instanceClient) restart(ctx context.Context, token string, force bool) (transferCounts, error) {
	body := map[string]any{"token": token}
	if force {
		body["confirmation"] = "强制关闭"
	}
	return c.postAction(ctx, "/api/restart", "restart", body)
}

func (c *instanceClient) postAction(ctx context.Context, path, action string, body map[string]any) (transferCounts, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return transferCounts{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(payload))
	if err != nil {
		return transferCounts{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Lan-Copy-Action", action)
	response, err := c.client.Do(request)
	if err != nil {
		return transferCounts{}, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return transferCounts{}, decodeError(response)
	}
	var result transferCounts
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&result); err != nil && !errors.Is(err, io.EOF) {
		return result, err
	}
	return result, nil
}

func decodeError(response *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	var payload struct {
		Error                string `json:"error"`
		RequiresConfirmation bool   `json:"requiresConfirmation"`
		Uploads              int    `json:"uploads"`
		Downloads            int    `json:"downloads"`
	}
	_ = json.Unmarshal(data, &payload)
	message := strings.TrimSpace(payload.Error)
	if message == "" {
		message = fmt.Sprintf("服务返回 %s", response.Status)
	}
	return &apiError{
		status:               response.StatusCode,
		message:              message,
		requiresConfirmation: payload.RequiresConfirmation,
		counts:               transferCounts{Uploads: payload.Uploads, Downloads: payload.Downloads},
	}
}

func waitUntilStopped(ctx context.Context, client *instanceClient) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		found, _ := client.probe(ctx)
		if !found {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("等待服务停止超时")
		case <-ticker.C:
		}
	}
}

func waitUntilRestarted(ctx context.Context, client *instanceClient, token string) (appInfo, error) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if found, _ := client.probe(ctx); found {
			if info, err := client.info(ctx); err == nil && info.RestartID == token {
				return info, nil
			}
		}
		select {
		case <-ctx.Done():
			return appInfo{}, fmt.Errorf("等待新实例就绪超时")
		case <-ticker.C:
		}
	}
}
