package build

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"path"
	"strings"
	"time"

	"github.com/alexmullins/zip"

	"phishguard/internal/payload/model"
	"phishguard/internal/secret"
)

// AttachmentResolver resolves an attachment ID to its bytes and display name.
type AttachmentResolver func(attachmentID string) (data []byte, name string, err error)

type DeliverableFile struct {
	Path         string `json:"path"`
	LogicalPath  string `json:"logical_path"`
	Role         string `json:"role"`
	ContentType  string `json:"content_type"`
	Size         int64  `json:"size_bytes"`
	SHA256       string `json:"sha256"`
	Entry        bool   `json:"entry,omitempty"`
	Transform    string `json:"name_transform,omitempty"`
	SourceNodeID string `json:"source_node_id,omitempty"`
}

type Deliverable struct {
	Filename string
	Kind     string // exe | binary | zip
	Data     []byte
	Password string
	Manifest DeliverableManifest
}

type DeliverableManifest struct {
	FormatVersion  int               `json:"format_version"`
	Filename       string            `json:"filename"`
	Kind           string            `json:"kind"`
	Entry          string            `json:"entry"`
	Container      string            `json:"container,omitempty"`
	Encryption     string            `json:"encryption,omitempty"`
	PasswordMode   string            `json:"password_mode,omitempty"`
	PasswordNeeded bool              `json:"password_needed"`
	Files          []DeliverableFile `json:"files"`
}

type deliveryInput struct {
	Profile     model.DeliveryProfileConfig
	Exe         []byte
	Resolver    AttachmentResolver
	PayloadID   string
	TargetLabel string
	OutputName  string
	Now         time.Time
}

type builtFile struct {
	node    model.DeliveryNode
	path    string
	logical string
	role    string
	ct      string
	data    []byte
}

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func contentTypeForName(name string) string {
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// buildDeliverable materializes the delivery tree and optional container.
func buildDeliverable(in deliveryInput) (*Deliverable, error) {
	if len(in.Profile.Nodes) == 0 {
		return nil, fmt.Errorf("delivery profile has no nodes")
	}
	container := in.Profile.Container
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}

	// Password is decided before rendering output names/text nodes.
	password := ""
	passwordMode := ""
	if container != nil && container.Type == "zip" {
		passwordMode = strings.TrimSpace(container.PasswordMode)
		if passwordMode == "" {
			passwordMode = "none"
		}
		enc := strings.TrimSpace(container.Encryption)
		if enc == "" {
			enc = "none"
		}
		if enc != "none" && passwordMode != "none" {
			switch passwordMode {
			case "fixed":
				password = container.Password
				if password == "" {
					return nil, fmt.Errorf("zip fixed password mode requires password")
				}
			case "per_target":
				code, err := secret.Code(16)
				if err != nil {
					return nil, fmt.Errorf("generate zip password: %w", err)
				}
				password = code
			default:
				return nil, fmt.Errorf("unknown zip password_mode %q", passwordMode)
			}
		}
	}
	vars := model.TemplateVars(in.PayloadID, in.TargetLabel, password, now)

	nodesByID := make(map[string]int, len(in.Profile.Nodes))
	for i, n := range in.Profile.Nodes {
		if n.ID == "" {
			return nil, fmt.Errorf("delivery node[%d] requires id", i)
		}
		if _, dup := nodesByID[n.ID]; dup {
			return nil, fmt.Errorf("duplicate delivery node id %q", n.ID)
		}
		nodesByID[n.ID] = i
	}
	entryID := in.Profile.Entry
	if entryID == "" {
		entryID = in.Profile.Nodes[0].ID
	}
	if _, ok := nodesByID[entryID]; !ok {
		return nil, fmt.Errorf("delivery entry %q does not reference a node", entryID)
	}

	built := make([]builtFile, len(in.Profile.Nodes))
	usedPaths := map[string]string{}
	for i, n := range in.Profile.Nodes {
		dir, err := model.SanitizeDirectory(model.RenderNameTemplate(n.Directory, vars))
		if err != nil {
			return nil, fmt.Errorf("node %s directory: %w", n.ID, err)
		}
		rawName := model.RenderNameTemplate(n.Filename, vars)
		if strings.TrimSpace(rawName) == "" {
			switch n.Type {
			case "executable":
				rawName = in.OutputName
				if rawName == "" {
					rawName = "agent.exe"
				}
			case "text":
				rawName = n.ID + ".txt"
			case "shortcut":
				rawName = n.ID + ".lnk"
			default:
				rawName = n.ID
			}
		}
		name := model.SanitizeSegment(rawName)
		if name == "" {
			return nil, fmt.Errorf("node %s has empty/invalid filename", n.ID)
		}
		name, err = model.ApplyNameTransform(name, n.NameTransform)
		if err != nil {
			return nil, fmt.Errorf("node %s: %w", n.ID, err)
		}
		fullPath := name
		logical := path.Join(dir, rawName)
		if dir != "" {
			fullPath = dir + "/" + name
			logical = dir + "/" + rawName
		}
		collisionKey := strings.ToLower(fullPath)
		if other, dup := usedPaths[collisionKey]; dup {
			return nil, fmt.Errorf("delivery path collision (case-insensitive) %q between nodes %s and %s", fullPath, other, n.ID)
		}
		usedPaths[collisionKey] = n.ID
		built[i] = builtFile{node: n, path: fullPath, logical: logical, role: n.Type}
	}

	// Resolve contents for non-shortcut nodes.
	for i := range built {
		bf := &built[i]
		switch bf.node.Type {
		case "executable":
			if bf.node.Source != "" && bf.node.Source != "runtime" {
				return nil, fmt.Errorf("executable node %s has unsupported source %q", bf.node.ID, bf.node.Source)
			}
			if len(in.Exe) == 0 {
				return nil, fmt.Errorf("executable node %s has no runtime build output", bf.node.ID)
			}
			bf.data = append([]byte(nil), in.Exe...)
			bf.ct = "application/vnd.microsoft.portable-executable"
		case "document":
			if strings.TrimSpace(bf.node.AssetID) == "" {
				return nil, fmt.Errorf("document node %s requires asset_id", bf.node.ID)
			}
			if in.Resolver == nil {
				return nil, fmt.Errorf("document node %s: attachment resolver not configured", bf.node.ID)
			}
			data, _, err := in.Resolver(bf.node.AssetID)
			if err != nil {
				return nil, fmt.Errorf("document node %s: %w", bf.node.ID, err)
			}
			if len(data) == 0 {
				return nil, fmt.Errorf("document node %s: attachment %s is empty", bf.node.ID, bf.node.AssetID)
			}
			bf.data = data
			bf.ct = contentTypeForName(bf.path)
		case "text":
			content := model.RenderNameTemplate(bf.node.Content, vars)
			bf.data = []byte(content)
			bf.ct = "text/plain; charset=utf-8"
		case "shortcut":
			// resolved in the second pass below
		default:
			return nil, fmt.Errorf("unknown delivery node type %q", bf.node.Type)
		}
	}

	// Resolve shortcuts now that every target path is known.
	for i := range built {
		bf := &built[i]
		if bf.node.Type != "shortcut" {
			continue
		}
		if strings.TrimSpace(bf.node.Target) == "" {
			return nil, fmt.Errorf("shortcut node %s requires target", bf.node.ID)
		}
		tidx, ok := nodesByID[bf.node.Target]
		if !ok || tidx == i {
			return nil, fmt.Errorf("shortcut node %s references unknown target %q", bf.node.ID, bf.node.Target)
		}
		target := built[tidx]
		if target.node.Type != "executable" && target.node.Type != "document" {
			return nil, fmt.Errorf("shortcut node %s target must be executable or document", bf.node.ID)
		}
		rel := RelativeLNKTarget(bf.path, target.path)
		desc := model.RenderNameTemplate(bf.node.Description, vars)
		args := model.RenderNameTemplate(bf.node.Arguments, vars)
		wd := model.RenderNameTemplate(bf.node.WorkingDir, vars)
		data, err := BuildLNK(rel, "", desc, args, wd)
		if err != nil {
			return nil, fmt.Errorf("shortcut node %s: %w", bf.node.ID, err)
		}
		bf.data = data
		bf.ct = "application/x-ms-shortcut"
	}

	manifest := DeliverableManifest{
		FormatVersion:  1,
		Entry:          "",
		Files:          make([]DeliverableFile, 0, len(built)),
		PasswordNeeded: password != "",
		PasswordMode:   passwordMode,
	}
	for _, bf := range built {
		entry := bf.node.ID == entryID
		if entry {
			if manifest.Entry == "" {
				manifest.Entry = bf.path
			}
		}
		manifest.Files = append(manifest.Files, DeliverableFile{
			Path:         bf.path,
			LogicalPath:  bf.logical,
			Role:         bf.role,
			ContentType:  bf.ct,
			Size:         int64(len(bf.data)),
			SHA256:       sha256HexBytes(bf.data),
			Entry:        entry,
			Transform:    bf.node.NameTransform,
			SourceNodeID: bf.node.ID,
		})
	}

	// Container packaging or direct single-file deliverable.
	containerType := "none"
	if container != nil && container.Type != "" {
		containerType = container.Type
	}
	switch containerType {
	case "none":
		if len(built) != 1 {
			return nil, fmt.Errorf("delivery without a container must produce exactly one file (got %d); use type=zip", len(built))
		}
		f := built[0]
		manifest.Filename = path.Base(f.path)
		manifest.Kind = "exe"
		if f.node.Type != "executable" {
			manifest.Kind = "binary"
		}
		return &Deliverable{
			Filename: manifest.Filename,
			Kind:     manifest.Kind,
			Data:     f.data,
			Password: password,
			Manifest: manifest,
		}, nil
	case "zip":
		cname := model.RenderNameTemplate(container.Filename, vars)
		cname = model.SanitizeSegment(cname)
		if cname == "" {
			if in.OutputName != "" {
				cname = strings.TrimSuffix(in.OutputName, path.Ext(in.OutputName)) + ".zip"
			} else {
				cname = "package.zip"
			}
		}
		if !strings.HasSuffix(strings.ToLower(cname), ".zip") {
			cname += ".zip"
		}
		enc := strings.TrimSpace(container.Encryption)
		if enc == "" {
			enc = "none"
		}
		if enc != "none" && enc != "aes256" {
			return nil, fmt.Errorf("unsupported zip encryption %q (supported: none, aes256)", enc)
		}
		if enc == "aes256" && password == "" {
			return nil, fmt.Errorf("zip encryption aes256 requires a password")
		}
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, bf := range built {
			fh := &zip.FileHeader{Name: bf.path, Method: zip.Deflate}
			if strings.EqualFold(container.Compression, "store") {
				fh.Method = zip.Store
			}
			fh.Flags |= 0x800 // UTF-8 names
			if enc == "aes256" {
				fh.SetPassword(password)
			}
			w, err := zw.CreateHeader(fh)
			if err != nil {
				return nil, fmt.Errorf("zip create %s: %w", bf.path, err)
			}
			if _, err := w.Write(bf.data); err != nil {
				return nil, fmt.Errorf("zip write %s: %w", bf.path, err)
			}
		}
		if err := zw.Close(); err != nil {
			return nil, fmt.Errorf("zip close: %w", err)
		}
		manifest.Filename = cname
		manifest.Kind = "zip"
		manifest.Container = "zip"
		manifest.Encryption = enc
		return &Deliverable{
			Filename: cname,
			Kind:     "zip",
			Data:     buf.Bytes(),
			Password: password,
			Manifest: manifest,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported container type %q", containerType)
	}
}

func (d *Deliverable) ManifestJSON() string {
	b, _ := json.Marshal(d.Manifest)
	return string(b)
}
