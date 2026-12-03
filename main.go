package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "github.com/nginxui/plugin-sdk-go"
)

type PluginConfig struct {
	RootDir     string `json:"root_dir"`
	AllowedEdit bool   `json:"allowed_edit"`
}

type FileManagerPlugin struct {
	mu     sync.RWMutex
	config PluginConfig
}

var protectedSystemPaths = []string{
	"/", "/bin", "/boot", "/dev", "/etc", "/lib", "/lib64",
	"/opt", "/proc", "/root", "/run", "/sbin", "/srv", "/sys", "/usr", "/var",
}

func NewFileManagerPlugin() *FileManagerPlugin {
	cfg := PluginConfig{
		RootDir:     "/var/www",
		AllowedEdit: true,
	}

	if rawCfg := os.Getenv("NGINX_UI_PLUGIN_CONFIG"); rawCfg != "" {
		_ = json.Unmarshal([]byte(rawCfg), &cfg)
	}
	if cfg.RootDir == "" {
		cfg.RootDir = "/var/www"
	}
	cfg.RootDir = filepath.Clean(cfg.RootDir)

	p := &FileManagerPlugin{config: cfg}
	p.loadSavedConfig()
	return p
}

func (p *FileManagerPlugin) getConfig() PluginConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.config
}

func (p *FileManagerPlugin) configFilePath() string {
	dataDir := os.Getenv("NGINX_UI_PLUGIN_DATA_DIR")
	if dataDir == "" {
		dataDir = "."
	}
	return filepath.Join(dataDir, "config.json")
}

func (p *FileManagerPlugin) loadSavedConfig() {
	data, err := os.ReadFile(p.configFilePath())
	if err == nil {
		p.mu.Lock()
		_ = json.Unmarshal(data, &p.config)
		if strings.TrimSpace(p.config.RootDir) == "" {
			p.config.RootDir = "/var/www"
		}
		p.config.RootDir = filepath.Clean(p.config.RootDir)
		p.mu.Unlock()
	}
}

func (p *FileManagerPlugin) applySettings(raw map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if rootDir, ok := raw["root_dir"].(string); ok && strings.TrimSpace(rootDir) != "" {
		p.config.RootDir = filepath.Clean(rootDir)
	}
	if allowedEdit, ok := raw["allowed_edit"].(bool); ok {
		p.config.AllowedEdit = allowedEdit
	}
}

func (p *FileManagerPlugin) resolveSafePath(requestedPath string) (string, error) {
	cfg := p.getConfig()
	rootAbs, err := filepath.Abs(cfg.RootDir)
	if err != nil {
		return "", err
	}

	cleanReq := filepath.Clean("/" + requestedPath)
	targetAbs := filepath.Join(rootAbs, cleanReq)

	if evalTarget, err := filepath.EvalSymlinks(targetAbs); err == nil {
		targetAbs = evalTarget
	}
	if evalRoot, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootAbs = evalRoot
	}

	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("access denied: path is outside root_dir")
	}

	return targetAbs, nil
}

func (p *FileManagerPlugin) isProtectedSystemPath(targetAbs string) bool {
	cfg := p.getConfig()
	rootAbs, _ := filepath.Abs(cfg.RootDir)
	cleanTarget := filepath.Clean(targetAbs)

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

func (p *FileManagerPlugin) requireEditAccess(targetAbs string, checkProtected bool) error {
	if !p.getConfig().AllowedEdit {
		return errors.New("read-only mode is active (allowed_edit = false)")
	}
	if checkProtected && p.isProtectedSystemPath(targetAbs) {
		return errors.New("operation denied: system or root directory is protected")
	}
	return nil
}

func copyRecursive(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyRecursive(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}

func extractZipArchive(srcZip, destDir string) error {
	r, err := zip.OpenReader(srcZip)
	if err != nil {
		return err
	}
	defer r.Close()

	cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)

	for _, f := range r.File {
		fpath := filepath.Join(destDir, f.Name)
		if !strings.HasPrefix(filepath.Clean(fpath)+string(os.PathSeparator), cleanDest) && filepath.Clean(fpath) != filepath.Clean(destDir) {
			return fmt.Errorf("illegal file path in zip: %s", f.Name)
		}

		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(fpath, os.ModePerm)
			continue
		}

		if err := os.MkdirAll(filepath.Dir(fpath), os.ModePerm); err != nil {
			return err
		}

		outFile, err := os.OpenFile(fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
		if err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			outFile.Close()
			return err
		}
		_, err = io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extractTarGzArchive(srcTarGz, destDir string) error {
	f, err := os.Open(srcTarGz)
	if err != nil {
		return err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		target := filepath.Join(destDir, header.Name)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanDest) && filepath.Clean(target) != filepath.Clean(destDir) {
			return fmt.Errorf("illegal file path in tar.gz: %s", header.Name)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			outFile, err := os.OpenFile(target, os.O_CREATE|os.O_RDWR|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return err
			}
			if _, err := io.Copy(outFile, tr); err != nil {
				outFile.Close()
				return err
			}
			outFile.Close()
		}
	}
	return nil
}

type FileItem struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	ModTime string `json:"mod_time"`
	Mode    string `json:"mode"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (p *FileManagerPlugin) HTTPHandler() http.Handler {
	mux := http.NewServeMux()

	// 1. LIST DIRECTORY
	mux.HandleFunc("GET /list", func(w http.ResponseWriter, r *http.Request) {
		reqPath := r.URL.Query().Get("path")
		if reqPath == "" {
			reqPath = "/"
		}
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
			info, _ := entry.Info()
			var size int64
			var modTime, modeStr string
			if info != nil {
				size = info.Size()
				modTime = info.ModTime().Format("2006-01-02 15:04:05")
				modeStr = fmt.Sprintf("%04o", info.Mode().Perm())
			}
			items = append(items, FileItem{
				Name:    entry.Name(),
				Path:    filepath.ToSlash(filepath.Join(reqPath, entry.Name())),
				IsDir:   entry.IsDir(),
				Size:    size,
				ModTime: modTime,
				Mode:    modeStr,
			})
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"path":         reqPath,
			"allowed_edit": p.getConfig().AllowedEdit,
			"items":        items,
		})
	})

	// 2. RECURSIVE SEARCH
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		basePath := r.URL.Query().Get("path")
		if basePath == "" {
			basePath = "/"
		}
		query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		if query == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "search query is required"})
			return
		}

		startAbs, err := p.resolveSafePath(basePath)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		rootAbs, _ := filepath.Abs(p.getConfig().RootDir)

		results := make([]FileItem, 0)
		_ = filepath.WalkDir(startAbs, func(path string, d fs.DirEntry, err error) error {
			if err != nil || path == startAbs {
				return nil
			}
			if len(results) >= 200 {
				return filepath.SkipAll
			}
			if strings.Contains(strings.ToLower(d.Name()), query) {
				rel, relErr := filepath.Rel(rootAbs, path)
				if relErr == nil {
					info, _ := d.Info()
					var size int64
					var modTime, modeStr string
					if info != nil {
						size = info.Size()
						modTime = info.ModTime().Format("2006-01-02 15:04:05")
						modeStr = fmt.Sprintf("%04o", info.Mode().Perm())
					}
					results = append(results, FileItem{
						Name:    d.Name(),
						Path:    "/" + filepath.ToSlash(rel),
						IsDir:   d.IsDir(),
						Size:    size,
						ModTime: modTime,
						Mode:    modeStr,
					})
				}
			}
			return nil
		})

		writeJSON(w, http.StatusOK, map[string]any{"items": results})
	})

	// 3. READ FILE
	mux.HandleFunc("GET /read", func(w http.ResponseWriter, r *http.Request) {
		targetAbs, err := p.resolveSafePath(r.URL.Query().Get("path"))
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		info, err := os.Stat(targetAbs)
		if err != nil || info.IsDir() {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid file or target is a directory"})
			return
		}
		if info.Size() > 5*1024*1024 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file size exceeds 5MB limit for text editor"})
			return
		}

		data, err := os.ReadFile(targetAbs)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{"content": string(data)})
	})

	// 4. DOWNLOAD / STREAM MEDIA PREVIEW
	mux.HandleFunc("GET /download", func(w http.ResponseWriter, r *http.Request) {
		targetAbs, err := p.resolveSafePath(r.URL.Query().Get("path"))
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		info, err := os.Stat(targetAbs)
		if err != nil || info.IsDir() {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cannot download a directory or missing file"})
			return
		}

		inline := r.URL.Query().Get("inline") == "1"
		disposition := "attachment"
		if inline {
			disposition = "inline"
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf(`%s; filename="%s"`, disposition, filepath.Base(targetAbs)))
		http.ServeFile(w, r, targetAbs)
	})

	// 5. CREATE NEW FILE / FOLDER
	mux.HandleFunc("POST /create", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path    string `json:"path"`
			IsDir   bool   `json:"is_dir"`
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
			return
		}

		targetAbs, err := p.resolveSafePath(body.Path)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(targetAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if _, err := os.Stat(targetAbs); err == nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "file or folder already exists"})
			return
		}

		if body.IsDir {
			err = os.MkdirAll(targetAbs, 0755)
		} else {
			err = os.WriteFile(targetAbs, []byte(body.Content), 0644)
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// 6. SAVE FILE
	mux.HandleFunc("POST /save", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
			return
		}

		targetAbs, err := p.resolveSafePath(body.Path)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(targetAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		if err := os.WriteFile(targetAbs, []byte(body.Content), 0644); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// 7. UPLOAD MULTIPART
	mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		dirPath := r.FormValue("path")
		file, header, err := r.FormFile("file")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		defer file.Close()

		targetAbs, err := p.resolveSafePath(filepath.Join(dirPath, filepath.Base(header.Filename)))
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(targetAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		dst, err := os.Create(targetAbs)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		defer dst.Close()

		if _, err := io.Copy(dst, file); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// 8. UPLOAD FROM URL
	mux.HandleFunc("POST /upload-url", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Dir      string `json:"dir"`
			URL      string `json:"url"`
			Filename string `json:"filename"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
			return
		}

		parsedURL, err := url.ParseRequestURI(body.URL)
		if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid URL (must be http/https)"})
			return
		}

		filename := strings.TrimSpace(body.Filename)
		if filename == "" {
			filename = filepath.Base(parsedURL.Path)
			if filename == "" || filename == "." || filename == "/" {
				filename = fmt.Sprintf("download-%d", time.Now().Unix())
			}
		}

		targetAbs, err := p.resolveSafePath(filepath.Join(body.Dir, filepath.Base(filename)))
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(targetAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		client := &http.Client{Timeout: 60 * time.Second}
		resp, err := client.Get(body.URL)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to download file: " + err.Error()})
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode >= 400 {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("remote server returned status %d", resp.StatusCode)})
			return
		}

		out, err := os.Create(targetAbs)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		defer out.Close()

		if _, err := io.Copy(out, resp.Body); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// 9. DUPLICATE
	mux.HandleFunc("POST /duplicate", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
			return
		}

		srcAbs, err := p.resolveSafePath(body.Path)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(srcAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		dir := filepath.Dir(srcAbs)
		ext := filepath.Ext(srcAbs)
		base := strings.TrimSuffix(filepath.Base(srcAbs), ext)

		dstAbs := filepath.Join(dir, fmt.Sprintf("%s_copy%s", base, ext))
		for i := 2; ; i++ {
			if _, err := os.Stat(dstAbs); os.IsNotExist(err) {
				break
			}
			dstAbs = filepath.Join(dir, fmt.Sprintf("%s_copy_%d%s", base, i, ext))
		}

		if err := copyRecursive(srcAbs, dstAbs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// 10. RENAME / MOVE
	mux.HandleFunc("POST /move", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Source      string `json:"source"`
			Destination string `json:"destination"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
			return
		}

		srcAbs, err := p.resolveSafePath(body.Source)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		dstAbs, err := p.resolveSafePath(body.Destination)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(srcAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(dstAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		if _, err := os.Stat(dstAbs); err == nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "destination already exists"})
			return
		}

		if err := os.Rename(srcAbs, dstAbs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// 11. COPY
	mux.HandleFunc("POST /copy", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Source      string `json:"source"`
			Destination string `json:"destination"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
			return
		}

		srcAbs, err := p.resolveSafePath(body.Source)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		dstAbs, err := p.resolveSafePath(body.Destination)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(dstAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		if _, err := os.Stat(dstAbs); err == nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "destination already exists"})
			return
		}

		if err := copyRecursive(srcAbs, dstAbs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// 12. CHMOD
	mux.HandleFunc("POST /chmod", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path      string `json:"path"`
			Mode      string `json:"mode"`
			Recursive bool   `json:"recursive"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
			return
		}

		targetAbs, err := p.resolveSafePath(body.Path)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(targetAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		parsedMode, err := strconv.ParseUint(strings.TrimSpace(body.Mode), 8, 32)
		if err != nil || parsedMode > 0777 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid octal permission mode (e.g. 0644 or 0755)"})
			return
		}

		perm := os.FileMode(parsedMode)
		if body.Recursive {
			err = filepath.WalkDir(targetAbs, func(path string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				return os.Chmod(path, perm)
			})
		} else {
			err = os.Chmod(targetAbs, perm)
		}

		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// 13. COMPRESS TO ZIP
	mux.HandleFunc("POST /zip", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Paths       []string `json:"paths"`
			Destination string   `json:"destination"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Paths) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload or empty paths"})
			return
		}

		dstAbs, err := p.resolveSafePath(body.Destination)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(dstAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		zipFile, err := os.Create(dstAbs)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		defer zipFile.Close()

		archive := zip.NewWriter(zipFile)
		defer archive.Close()

		for _, rawSrc := range body.Paths {
			srcAbs, err := p.resolveSafePath(rawSrc)
			if err != nil {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
				return
			}
			baseDir := filepath.Dir(srcAbs)
			err = filepath.Walk(srcAbs, func(path string, info os.FileInfo, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				header, err := zip.FileInfoHeader(info)
				if err != nil {
					return err
				}
				relPath, err := filepath.Rel(baseDir, path)
				if err != nil {
					return err
				}
				header.Name = filepath.ToSlash(relPath)
				if info.IsDir() {
					header.Name += "/"
				} else {
					header.Method = zip.Deflate
				}

				writer, err := archive.CreateHeader(header)
				if err != nil || info.IsDir() {
					return err
				}
				file, err := os.Open(path)
				if err != nil {
					return err
				}
				defer file.Close()
				_, err = io.Copy(writer, file)
				return err
			})
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}

		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// 14. EXTRACT ARCHIVE (.zip / .tar.gz / .tgz)
	mux.HandleFunc("POST /extract", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path string `json:"path"`
			Dir  string `json:"dir"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
			return
		}

		srcAbs, err := p.resolveSafePath(body.Path)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		destDirAbs, err := p.resolveSafePath(body.Dir)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(destDirAbs, false); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		lower := strings.ToLower(srcAbs)
		switch {
		case strings.HasSuffix(lower, ".zip"):
			err = extractZipArchive(srcAbs, destDirAbs)
		case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
			err = extractTarGzArchive(srcAbs, destDirAbs)
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported archive format (supports .zip, .tar.gz, .tgz)"})
			return
		}

		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// 15. DELETE
	mux.HandleFunc("DELETE /delete", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Path == "" {
			body.Path = r.URL.Query().Get("path")
		}

		targetAbs, err := p.resolveSafePath(body.Path)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
		if err := p.requireEditAccess(targetAbs, true); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}

		if err := os.RemoveAll(targetAbs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	// GET /config
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, p.getConfig())
	})

	// POST /config
	mux.HandleFunc("POST /config", func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
			return
		}
		p.applySettings(raw)
		if bytes, err := json.MarshalIndent(p.getConfig(), "", "  "); err == nil {
			_ = os.WriteFile(p.configFilePath(), bytes, 0600)
		}
		writeJSON(w, http.StatusOK, map[string]bool{"success": true})
	})

	return mux
}

func main() {
	plugin := NewFileManagerPlugin()
	sdk.Serve(sdk.Plugin{
		HTTP: plugin.HTTPHandler(),
	})
}
