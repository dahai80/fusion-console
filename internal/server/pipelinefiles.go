package server

import (
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Pipeline project files: the project's working tree lives at
// <config-root>/<code>/ (docs/, deploy/, and whatever code the stages wrote).
// These two read-only routes let the task drawer list, open and preview what
// a project actually produced — until now the drawer only showed doc names.

const (
	pipelineFilesMax     = 500
	pipelineFileMaxBytes = 4 << 20
)

type pipelineFileOut struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	MTime string `json:"mtime"`
	Kind  string `json:"kind"`
}

type pipelineFilesOut struct {
	Dir       string            `json:"dir"`
	Files     []pipelineFileOut `json:"files"`
	Preview   string            `json:"preview,omitempty"`
	Truncated bool              `json:"truncated,omitempty"`
}

// pipelineFileKind buckets a file for the drawer: html is previewable in a
// sandboxed frame, doc/code/data render as text, image renders inline.
func pipelineFileKind(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm":
		return "html"
	case ".md", ".markdown", ".txt", ".rst":
		return "doc"
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp":
		return "image"
	case ".json", ".yaml", ".yml", ".toml", ".csv", ".xml", ".ini", ".env.example":
		return "data"
	case ".js", ".mjs", ".ts", ".tsx", ".jsx", ".css", ".py", ".go", ".rs", ".java", ".c", ".h", ".cpp", ".sh", ".sql", ".vue", ".swift", ".kt", ".rb", ".php":
		return "code"
	}
	return "other"
}

// pipelineProjectDir resolves the on-disk tree of a project code after
// confirming the code names a real domain-factory project — the code is never
// trusted as a path segment on its own (config-root also holds sources/ and
// team config that must not be browsable).
func (s *Server) pipelineProjectDir(code string) (string, error) {
	if code == "" || strings.ContainsAny(code, "/\\") || strings.HasPrefix(code, ".") {
		return "", &pipelineBadInputError{errors.New("invalid project code")}
	}
	proj, err := s.resolveProjectByCode(code)
	if err != nil {
		return "", err
	}
	if proj == nil {
		return "", errPipelineProjectUnknown
	}
	return filepath.Join(domainFactoryConfigRoot(), proj.Code), nil
}

var errPipelineProjectUnknown = errors.New("unknown project")

func pipelineFilesError(w http.ResponseWriter, err error) {
	var bad *pipelineBadInputError
	switch {
	case errors.As(err, &bad):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, errPipelineProjectUnknown), errors.Is(err, fs.ErrNotExist):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	default:
		pipelineMutationError(w, err)
	}
}

func (s *Server) handlePipelineTaskFiles(w http.ResponseWriter, r *http.Request) {
	if !s.domainFactoryEnabled() {
		pipelineMutationError(w, errors.New("domain-factory integration is not enabled"))
		return
	}
	dir, err := s.pipelineProjectDir(r.PathValue("id"))
	if err != nil {
		pipelineFilesError(w, err)
		return
	}
	out := pipelineFilesOut{Dir: dir, Files: []pipelineFileOut{}}
	if _, err := os.Stat(dir); err != nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if p != dir && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "__pycache__") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if len(out.Files) >= pipelineFilesMax {
			out.Truncated = true
			return filepath.SkipAll
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		out.Files = append(out.Files, pipelineFileOut{
			Path:  filepath.ToSlash(rel),
			Size:  info.Size(),
			MTime: info.ModTime().UTC().Format(time.RFC3339),
			Kind:  pipelineFileKind(name),
		})
		return nil
	})
	sort.SliceStable(out.Files, func(i, j int) bool { return out.Files[i].MTime > out.Files[j].MTime })
	out.Preview = pipelinePreviewEntry(out.Files)
	writeJSON(w, http.StatusOK, out)
}

// pipelinePreviewEntry picks the runnable product: a top-most index.html,
// else the shallowest html file.
func pipelinePreviewEntry(files []pipelineFileOut) string {
	best, bestDepth := "", 1<<30
	for _, f := range files {
		if f.Kind != "html" {
			continue
		}
		depth := strings.Count(f.Path, "/") * 2
		if !strings.EqualFold(filepath.Base(f.Path), "index.html") {
			depth++
		}
		if depth < bestDepth || (depth == bestDepth && f.Path < best) {
			best, bestDepth = f.Path, depth
		}
	}
	return best
}

func (s *Server) handlePipelineTaskFile(w http.ResponseWriter, r *http.Request) {
	if !s.domainFactoryEnabled() {
		pipelineMutationError(w, errors.New("domain-factory integration is not enabled"))
		return
	}
	dir, err := s.pipelineProjectDir(r.PathValue("id"))
	if err != nil {
		pipelineFilesError(w, err)
		return
	}
	rel := r.URL.Query().Get("path")
	clean := filepath.Clean(filepath.FromSlash(rel))
	if rel == "" || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		pipelineFilesError(w, &pipelineBadInputError{errors.New("invalid file path")})
		return
	}
	for _, seg := range strings.Split(filepath.ToSlash(clean), "/") {
		if strings.HasPrefix(seg, ".") {
			pipelineFilesError(w, &pipelineBadInputError{errors.New("invalid file path")})
			return
		}
	}
	full := filepath.Join(dir, clean)
	// Symlinks must not lead out of the project tree.
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		pipelineFilesError(w, err)
		return
	}
	realFull, err := filepath.EvalSymlinks(full)
	if err != nil {
		pipelineFilesError(w, err)
		return
	}
	if inside, _ := filepath.Rel(realDir, realFull); inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) || filepath.IsAbs(inside) {
		pipelineFilesError(w, &pipelineBadInputError{errors.New("invalid file path")})
		return
	}
	info, err := os.Stat(realFull)
	if err != nil || !info.Mode().IsRegular() {
		pipelineFilesError(w, fs.ErrNotExist)
		return
	}
	if info.Size() > pipelineFileMaxBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file too large to open here", "path": realFull})
		return
	}
	data, err := os.ReadFile(realFull)
	if err != nil {
		pipelineFilesError(w, err)
		return
	}
	forceDownload := r.URL.Query().Get("download") == "1" || strings.EqualFold(r.URL.Query().Get("download"), "true")
	ctype := mime.TypeByExtension(strings.ToLower(filepath.Ext(realFull)))
	switch pipelineFileKind(realFull) {
	case "html":
		if forceDownload {
			ctype = "application/octet-stream"
		} else {
			ctype = "text/html; charset=utf-8"
		}
	case "image":
		if ctype == "" {
			ctype = "application/octet-stream"
		}
	case "doc", "code", "data":
		ctype = "text/plain; charset=utf-8"
	default:
		if ctype == "" {
			ctype = "application/octet-stream"
		}
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if forceDownload {
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(realFull)}); cd != "" {
			h.Set("Content-Disposition", cd)
		}
	} else {
		// Generated pages run in an opaque origin: scripts work (a game must
		// run), but they can never reach the console's cookies or API.
		h.Set("Content-Security-Policy", "sandbox allow-scripts allow-pointer-lock")
	}
	_, _ = w.Write(data)
}
