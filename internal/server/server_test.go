package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"bynd-cms-backend/internal/auth"
	"bynd-cms-backend/internal/config"
)

func TestLoginAndCommunityProxy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Token") != "internal-secret" {
			t.Fatal("internal token was not forwarded")
		}
		_, _ = w.Write([]byte(`{"code":200000,"msg":"OK","data":{"items":[]}}`))
	}))
	defer upstream.Close()

	cfg := config.Config{
		HTTPAddr: ":0", BYNDAPIBaseURL: upstream.URL, InternalToken: "internal-secret",
		JWTSecret: "01234567890123456789012345678901", AdminUsername: "Admin", AdminPassword: "123456",
		AllowedOrigins: []string{"http://localhost:3006"}, RequestTimeout: time.Second,
	}
	engine := New(cfg)

	login := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"userName":"Admin","password":"123456"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(login, request)
	if login.Code != http.StatusOK {
		t.Fatalf("login status = %d: %s", login.Code, login.Body.String())
	}
	var response struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/api/wellness/vitality?considerTraining=false&algorithmVersion=1", "/api/wellness/vitality/user-id", "/api/wellness/heart-measurements?waveformKind=ppg"} {
		denied := httptest.NewRecorder()
		engine.ServeHTTP(denied, httptest.NewRequest(http.MethodGet, path, nil))
		if denied.Code != http.StatusUnauthorized {
			t.Fatalf("unprotected wellness endpoint %s: %d", path, denied.Code)
		}
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", response.Data.Token)
		req.Header.Set("Accept-Language", "pt-BR")
		success := httptest.NewRecorder()
		engine.ServeHTTP(success, req)
		if success.Code != http.StatusOK {
			t.Fatalf("wellness endpoint %s: %d: %s", path, success.Code, success.Body.String())
		}
	}

	groups := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/api/community/groups?status=active", nil)
	request.Header.Set("Authorization", response.Data.Token)
	engine.ServeHTTP(groups, request)
	if groups.Code != http.StatusOK {
		t.Fatalf("groups status = %d: %s", groups.Code, groups.Body.String())
	}

	sleep := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/api/wellness/sleep?page=1&pageSize=20", nil)
	request.Header.Set("Authorization", response.Data.Token)
	engine.ServeHTTP(sleep, request)
	if sleep.Code != http.StatusOK {
		t.Fatalf("sleep status = %d: %s", sleep.Code, sleep.Body.String())
	}

	dashboard := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/api/wellness/diaries/dashboard?startDate=2026-09-01&endDate=2026-09-30", nil)
	request.Header.Set("Authorization", response.Data.Token)
	engine.ServeHTTP(dashboard, request)
	if dashboard.Code != http.StatusOK {
		t.Fatalf("diary dashboard status = %d: %s", dashboard.Code, dashboard.Body.String())
	}

	devices := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/api/devices?page=1&pageSize=20", nil)
	request.Header.Set("Authorization", response.Data.Token)
	engine.ServeHTTP(devices, request)
	if devices.Code != http.StatusOK {
		t.Fatalf("devices status = %d: %s", devices.Code, devices.Body.String())
	}

	users := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/api/users?page=1&pageSize=20", nil)
	request.Header.Set("Authorization", response.Data.Token)
	request.Header.Set("Accept-Language", "pt-BR")
	engine.ServeHTTP(users, request)
	if users.Code != http.StatusOK {
		t.Fatalf("users status = %d: %s", users.Code, users.Body.String())
	}
}

func TestFirmwarePublicationRequiresAdministratorAndForwardsMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const metadata = `{"deviceModelId":"test-model","version":"0.0.8"}`
	forwarded := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		forwarded <- string(body)
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/internal/cms/devices/firmware-releases" ||
			r.Header.Get("X-Internal-Token") != "device-test-token" || r.Header.Get("X-Reviewer-ID") != "operator" ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected firmware release forwarding: %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":200000,"msg":"OK","data":{"id":"test"}}`))
	}))
	defer upstream.Close()
	cfg := config.Config{
		BYNDAPIBaseURL: upstream.URL, InternalToken: "device-test-token",
		JWTSecret: "test-firmware-cms-secret", RequestTimeout: time.Second,
	}
	engine := New(cfg)
	for _, test := range []struct {
		role string
		want int
	}{{"", http.StatusUnauthorized}, {"R_USER", http.StatusForbidden}, {"R_SUPER", http.StatusOK}} {
		request := httptest.NewRequest(http.MethodPost, "/api/devices/firmware-releases", bytes.NewBufferString(metadata))
		if test.role != "" {
			token, err := auth.NewService(cfg.JWTSecret).Issue("operator", test.role, "access", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		if response.Code != test.want {
			t.Fatalf("role %q returned %d, want %d: %s", test.role, response.Code, test.want, response.Body)
		}
	}
	if len(forwarded) != 1 || <-forwarded != metadata {
		t.Fatal("only the authorized metadata should reach BYND")
	}
}
