package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	sdk "github.com/nginxui/plugin-sdk-go"
)

type PluginConfig struct {
	RootDir     string
	AllowedEdit bool
}

type FileManagerPlugin struct {
	mu     sync.RWMutex
	config PluginConfig
}

// Daftar direktori sistem yang dilarang keras untuk dimodifikasi/dihapus
var protectedSystemPaths = []string{
	"/", "/bin", "/boot", "/dev", "/etc", "/lib", "/lib64",
	"/opt", "/proc", "/root", "/run", "/sbin", "/srv", "/sys", "/usr", "/var",
}

func NewFileManagerPlugin() *FileManagerPlugin {
	return &FileManagerPlugin{
		config: PluginConfig{
			RootDir:     "/var/www", // Default aman, hindari "/"
			AllowedEdit: false,
		},
	}
}

// Configure dipanggil otomatis oleh Nginx UI saat plugin start atau config disimpan
func (p *FileManagerPlugin) Configure(ctx context.Context, raw map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if v, ok := raw["root_dir"].(string); ok && strings.TrimSpace(v) != "" {
		p.config.RootDir = filepath.Clean(v)
	}
	if v, ok := raw["allowed_edit"].(bool); ok {
		p.config.AllowedEdit = v
	}
	return nil
}

func (p *FileManagerPlugin) getConfig() PluginConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.config
}

// resolveSafePath memvalidasi path agar tetap berada di dalam RootDir (anti path-traversal)
func (p *FileManagerPlugin) resolveSafePath(requestedPath string) (string, error) {
	cfg := p.getConfig()
	rootAbs, err := filepath.Abs(cfg.RootDir)
	if err != nil {
		return "", err
	}

	// Gabungkan requestedPath sebagai path relatif terhadap RootDir
	cleanReq := filepath.Clean("/" + requestedPath)
	targetAbs := filepath.Join(rootAbs, cleanReq)

	// Evaluasi symlink jika target sudah ada untuk mencegah symlink escape
	if evalTarget, err := filepath.EvalSymlinks(targetAbs); err == nil {
		targetAbs = evalTarget
	}
	if evalRoot, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootAbs = evalRoot
	}

	// Pastikan targetAbs berada di dalam rootAbs
	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("akses ditolak: path berada di luar root_dir")
	}

	return targetAbs, nil
}

// isProtectedSystemPath mengecek apakah path adalah root_dir itu sendiri atau folder sistem inti
func (p *FileManagerPlugin) isProtectedSystemPath(targetAbs string) bool {
	cfg := p.getConfig()
	rootAbs, _ := filepath.Abs(cfg.RootDir)
	cleanTarget := filepath.Clean(targetAbs)

	// Cegah penghapusan direktori root_dir itu sendiri
	if cleanTarget == filepath.Clean(rootAbs) {
		return true
	}

	for _, sysPath := range protectedSystemPaths {
		if cleanTarget == sysPath {
			return true
		}
	}
	return false
}

// requireEditAccess memastikan allowed_edit aktif dan path bukan folder sistem
func (p *FileManagerPlugin) requireEditAccess(targetAbs string) error {
	if !p.getConfig().AllowedEdit {
		return errors.New("operasi edit/hapus dinonaktifkan dalam konfigurasi plugin (allowed_edit = false)")
	}
	if p.isProtectedSystemPath(targetAbs) {
		return errors.New("operasi ditolak: direktori sistem atau root directory dilindungi")
	}
	return nil
}

// --- HTTP Handlers ---

type FileItem struct {
	Name  string `json:"name"`
	IsDir bool   `json:"is_dir"`
}

type ListResponse struct {
	Path        string `json:"path"`
	AllowedEdit bool   `json:"allowed_edit"`
	Data        struct {
		Items []FileItem `json:"items"`
	} `json:"data"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (p *FileManagerPlugin) HTTPHandler() http.Handler {
	mux := http.NewServeMux()

	// GET /list?path=/subfolder
	mux.HandleFunc("GET /list", func(w http.ResponseWriter, r *http.Request) {
		reqPath := r.URL.Query().Get("path")
		targetAbs, err := p.resolveSafePath(reqPath)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		entries, err := os.ReadDir(targetAbs)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}

		items := make([]FileItem, 0, len(entries))
		for _, entry := range entries {
			items = append(items, FileItem{
				Name:  entry.Name(),
				IsDir: entry.IsDir(),
			})
		}

		// Kembalikan path relatif terhadap root_dir agar struktur OS asli tidak terekspos
		rootAbs, _ := filepath.Abs(p.getConfig().RootDir)
		relPath, _ := filepath.Rel(rootAbs, targetAbs)
		displayPath := "/"
		if relPath != "." {
			displayPath = "/" + filepath.ToSlash(relPath)
		}

		var resp ListResponse
		resp.Path = displayPath
		resp.AllowedEdit = p.getConfig().AllowedEdit
		resp.Data.Items = items

		writeJSON(w, http.StatusOK, resp)
	})

	// DELETE /delete?path=/subfolder/file.txt
	mux.HandleFunc("DELETE /delete", func(w http.ResponseWriter, r *http.Request) {
		reqPath := r.URL.Query().Get("path")
		targetAbs, err := p.resolveSafePath(reqPath)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		if err := p.requireEditAccess(targetAbs); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		if err := os.RemoveAll(targetAbs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	return mux
}

func main() {
	plugin := NewFileManagerPlugin()
	sdk.Serve(sdk.Plugin{
		HTTP:      plugin.HTTPHandler(),
		Configure: plugin.Configure,
	})
}
