package firmware

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
)

func TestFirmwareInfoProductCheck(t *testing.T) {
	tests := []struct {
		name  string
		value string
		check func(t *testing.T, value any)
	}{
		{"null", `null`, func(t *testing.T, value any) {
			if value != nil {
				t.Fatalf("got %#v, want nil", value)
			}
		}},
		{"string", `"ok"`, func(t *testing.T, value any) {
			if value != "ok" {
				t.Fatalf("got %#v, want ok", value)
			}
		}},
		{"object", `{"status":"ok","upgrade_packages":[]}`, func(t *testing.T, value any) {
			object, ok := value.(map[string]any)
			if !ok || object["status"] != "ok" {
				t.Fatalf("got %#v, want object with status ok", value)
			}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/core/firmware/info" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.Error(w, "unexpected request", http.StatusNotFound)
					return
				}
				fmt.Fprintf(w, `{"product":{"product_check":%s},"package":[{"name":"os-acme-client","installed":"1"}]}`, tt.value)
			}))
			defer server.Close()

			controller := Controller{Api: api.NewClient(api.Options{Uri: server.URL, Logger: log.New(io.Discard, "", 0)})}
			result, err := controller.FirmwareInfo(context.Background())
			if err != nil {
				t.Fatalf("FirmwareInfo: %v", err)
			}
			tt.check(t, result.Product.ProductCheck)
			if len(result.Package) != 1 || result.Package[0].Name != "os-acme-client" || result.Package[0].Installed != "1" {
				t.Fatalf("unexpected packages: %#v", result.Package)
			}
		})
	}
}

func newTestController(t *testing.T, method, path, body string) Controller {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method || r.URL.Path != path {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	return Controller{Api: api.NewClient(api.Options{Uri: server.URL, Logger: log.New(io.Discard, "", 0)})}
}

// The body is a trimmed OPNsense 26.7 response with pending updates.
func TestFirmwareStatusPendingUpdate(t *testing.T) {
	controller := newTestController(t, http.MethodGet, "/api/core/firmware/status", `{
		"api_version":"2","connection":"ok","download_size":"216MiB","last_check":"Fri Dec  4 09:51:47 UTC 2026",
		"needs_reboot":"1","os_version":"FreeBSD 15.1-RELEASE-p1","product_target":"opnsense","product_version":"26.7",
		"repository":"ok","upgrade_needs_reboot":"0","downgrade_packages":[],"reinstall_packages":[],"remove_packages":[],
		"new_packages":[{"name":"py313-httpcore2","repository":"OPNsense","version":"2.16.0"}],
		"upgrade_packages":[{"name":"acme.sh","repository":"OPNsense","current_version":"3.1.6","new_version":"3.1.7"}],
		"product":{"product_version":"26.7","product_latest":"26.7.10p2","product_check":{"status":"ok"}},
		"all_packages":{"acme.sh":{"reason":"upgrade","old":"3.1.6","new":"3.1.7","repository":"OPNsense","name":"acme.sh"}},
		"status_msg":"There are 2 updates available, total download size is 341.4MiB. This update requires a reboot.",
		"status_reboot":"1","status":"update"}`)
	result, err := controller.FirmwareStatus(context.Background())
	if err != nil {
		t.Fatalf("FirmwareStatus: %v", err)
	}
	if result.Status != "update" || result.StatusReboot != "1" || result.NeedsReboot != "1" || result.ProductVersion != "26.7" {
		t.Fatalf("unexpected status: %#v", result)
	}
	if result.Product.ProductLatest != "26.7.10p2" || result.LastCheck == "" || result.OsVersion == "" {
		t.Fatalf("unexpected product details: %#v", result)
	}
	if len(result.UpgradePackages) != 1 || result.UpgradePackages[0].NewVersion != "3.1.7" || len(result.NewPackages) != 1 {
		t.Fatalf("unexpected packages: %#v %#v", result.UpgradePackages, result.NewPackages)
	}
}

// Without a previous check OPNsense returns only the product and a hint.
func TestFirmwareStatusWithoutCheck(t *testing.T) {
	controller := newTestController(t, http.MethodGet, "/api/core/firmware/status",
		`{"product":{"product_version":"26.7","product_check":null},"status_msg":"Firmware status requires to check for update first to provide more information.","status":"none"}`)
	result, err := controller.FirmwareStatus(context.Background())
	if err != nil {
		t.Fatalf("FirmwareStatus: %v", err)
	}
	if result.Status != "none" || result.Product.ProductCheck != nil || len(result.UpgradePackages) != 0 {
		t.Fatalf("unexpected status: %#v", result)
	}
}

func TestFirmwareJobCalls(t *testing.T) {
	for name, call := range map[string]func(Controller) (*FirmwareJobResult, error){
		"/api/core/firmware/check":  func(c Controller) (*FirmwareJobResult, error) { return c.FirmwareCheck(context.Background()) },
		"/api/core/firmware/update": func(c Controller) (*FirmwareJobResult, error) { return c.FirmwareUpdate(context.Background()) },
	} {
		t.Run(name, func(t *testing.T) {
			controller := newTestController(t, http.MethodPost, name, `{"msg_uuid":"dc16940c-0cce-4281-8c76-7acfed852553","status":"ok"}`)
			result, err := call(controller)
			if err != nil {
				t.Fatalf("call: %v", err)
			}
			if result.Status != "ok" || result.MsgUUID == "" {
				t.Fatalf("unexpected result: %#v", result)
			}
		})
	}
}

func TestFirmwareUpgradeStatusAndRunning(t *testing.T) {
	upgrade := newTestController(t, http.MethodGet, "/api/core/firmware/upgradestatus",
		`{"status":"reboot","log":"Fetching packages...\n***REBOOT***"}`)
	status, err := upgrade.FirmwareUpgradeStatus(context.Background())
	if err != nil {
		t.Fatalf("FirmwareUpgradeStatus: %v", err)
	}
	if status.Status != "reboot" || status.Log == "" {
		t.Fatalf("unexpected upgrade status: %#v", status)
	}
	running := newTestController(t, http.MethodGet, "/api/core/firmware/running", `{"status":"ready"}`)
	state, err := running.FirmwareRunning(context.Background())
	if err != nil {
		t.Fatalf("FirmwareRunning: %v", err)
	}
	if state.Status != "ready" {
		t.Fatalf("unexpected running status: %#v", state)
	}
}
