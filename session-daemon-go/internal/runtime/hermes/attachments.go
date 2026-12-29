package hermes

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
	"unicode"
)

func validateAttachments(values []any) error {
	if len(values) > 32 {
		return fmt.Errorf("too many native attachments")
	}
	allowed := map[string]bool{
		"application/excel":                                                           true,
		"application/javascript":                                                      true,
		"application/json":                                                            true,
		"application/ksdps":                                                           true,
		"application/kset":                                                            true,
		"application/kswps":                                                           true,
		"application/msword":                                                          true,
		"application/octet-stream":                                                    true,
		"application/pdf":                                                             true,
		"application/rtf":                                                             true,
		"application/sql":                                                             true,
		"application/toml":                                                            true,
		"application/vnd.ms-excel":                                                    true,
		"application/vnd.ms-excel.sheet.binary.macroenabled.12":                       true,
		"application/vnd.ms-excel.sheet.macroenabled.12":                              true,
		"application/vnd.ms-excel.template.macroenabled.12":                           true,
		"application/vnd.ms-office":                                                   true,
		"application/vnd.ms-powerpoint":                                               true,
		"application/vnd.ms-powerpoint.presentation.macroenabled.12":                  true,
		"application/vnd.ms-word.document.macroenabled.12":                            true,
		"application/vnd.ms-works":                                                    true,
		"application/vnd.oasis.opendocument.presentation":                             true,
		"application/vnd.oasis.opendocument.spreadsheet":                              true,
		"application/vnd.oasis.opendocument.text":                                     true,
		"application/vnd.openxmlformats-officedocument.presentationml.presentation":   true,
		"application/vnd.openxmlformats-officedocument.presentationml.slideshow":      true,
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":           true,
		"application/vnd.openxmlformats-officedocument.spreadsheetml.template":        true,
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document":     true,
		"application/vnd.openxmlformats-officedocument.wordprocessingml.template":     true,
		"application/wps-office.doc":                                                  true,
		"application/wps-office.docx":                                                 true,
		"application/wps-office.dps":                                                  true,
		"application/wps-office.et":                                                   true,
		"application/wps-office.ppt":                                                  true,
		"application/wps-office.pptx":                                                 true,
		"application/wps-office.wps":                                                  true,
		"application/wps-office.xls":                                                  true,
		"application/wps-office.xlsx":                                                 true,
		"application/x-excel":                                                         true,
		"application/x-msexcel":                                                       true,
		"application/x-yaml":                                                          true,
		"application/x-zip-compressed":                                                true,
		"application/xml":                                                             true,
		"application/yaml":                                                            true,
		"application/zip":                                                             true,
		"audio/aac":                                                                   true,
		"audio/flac":                                                                  true,
		"audio/mp3":                                                                   true,
		"audio/mp4":                                                                   true,
		"audio/mpeg":                                                                  true,
		"audio/ogg":                                                                   true,
		"audio/wav":                                                                   true,
		"audio/webm":                                                                  true,
		"audio/x-m4a":                                                                 true,
		"audio/x-wav":                                                                 true,
		"image/gif":                                                                   true,
		"image/jpeg":                                                                  true,
		"image/png":                                                                   true,
		"image/webp":                                                                  true,
		"text/css":                                                                    true,
		"text/csv":                                                                    true,
		"text/html":                                                                   true,
		"text/javascript":                                                             true,
		"text/markdown":                                                               true,
		"text/plain":                                                                  true,
		"text/rtf":                                                                    true,
		"text/tab-separated-values":                                                   true,
		"text/toml":                                                                   true,
		"text/x-markdown":                                                             true,
		"text/x-sql":                                                                  true,
		"text/x-yaml":                                                                 true,
		"text/xml":                                                                    true,
		"text/yaml":                                                                   true,
		"video/3gpp":                                                                  true,
		"video/mp2t":                                                                  true,
		"video/mp4":                                                                   true,
		"video/mpeg":                                                                  true,
		"video/ogg":                                                                   true,
		"video/quicktime":                                                             true,
		"video/webm":                                                                  true,
		"video/x-flv":                                                                 true,
		"video/x-m4v":                                                                 true,
		"video/x-matroska":                                                            true,
		"video/x-msvideo":                                                             true,
	}
	total := 0
	for _, value := range values {
		attachment, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid native attachment")
		}
		name, _ := attachment["name"].(string)
		media, _ := attachment["media_type"].(string)
		encoded, ok := attachment["content_base64"].(string)
		if name == "" || len(name) > 256 || name == "." || name == ".." || strings.ContainsAny(name, "/\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return fmt.Errorf("invalid native attachment name")
		}
		if !allowed[media] {
			return fmt.Errorf("unsupported native attachment media type")
		}
		if !ok || len(encoded) > 13981016 {
			return fmt.Errorf("invalid native attachment encoding")
		}
		data, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil {
			return fmt.Errorf("invalid native attachment encoding")
		}
		total += len(data)
		if total > 10*1024*1024 {
			return fmt.Errorf("total native attachment size exceeds limit")
		}
	}
	return nil
}

func (a *Adapter) rollbackImages(ctx context.Context, handle string, paths []string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	var failures []string
	for _, path := range paths {
		if _, err := a.rpc(cleanup, "image.detach", map[string]any{"session_id": handle, "path": path}); err != nil {
			failures = append(failures, err.Error())
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("native attachment rollback failed: %s", strings.Join(failures, "; "))
	}
	return nil
}

func (a *Adapter) attachInputs(ctx context.Context, handle, text string, values []any) (string, []any, error) {
	images := []string{}
	staged := []any{}
	refs := []string{}
	for _, value := range values {
		attachment := value.(map[string]any)
		name, media, encoded := attachment["name"].(string), attachment["media_type"].(string), attachment["content_base64"].(string)
		var result map[string]any
		var err error
		if strings.HasPrefix(media, "image/") {
			result, err = a.rpc(ctx, "image.attach_bytes", map[string]any{"session_id": handle, "filename": name, "content_base64": encoded})
		} else {
			result, err = a.rpc(ctx, "file.attach", map[string]any{"session_id": handle, "name": name, "data_url": "data:" + media + ";base64," + encoded})
		}
		if err == nil && result["attached"] != true {
			err = fmt.Errorf("native attachment was not confirmed")
		}
		if err == nil && a.canonical && strings.HasPrefix(media, "image/") {
			path, _ := result["path"].(string)
			mime, _ := result["mime"].(string)
			if path == "" || (mime != "image/png" && mime != "image/jpeg" && mime != "image/gif" && mime != "image/webp") {
				err = fmt.Errorf("native image staging omitted path or mime")
			} else {
				staged = append(staged, map[string]any{"path": path, "mime": mime})
			}
		}
		if err != nil {
			// Canonical uploads are staging-only; no queued images exist to detach.
			if !a.canonical {
				if rollbackErr := a.rollbackImages(ctx, handle, images); rollbackErr != nil {
					return "", nil, fmt.Errorf("attachment failed: %w; %v", err, rollbackErr)
				}
			}
			return "", nil, fmt.Errorf("native attachment failed before prompt submission: %w", err)
		}
		if strings.HasPrefix(media, "image/") {
			if path, ok := result["path"].(string); ok && path != "" {
				images = append(images, path)
			}
		} else if ref, ok := result["ref_text"].(string); ok && ref != "" {
			refs = append(refs, ref)
		}
	}
	if len(refs) > 0 {
		text = strings.Join(append(refs, text), "\n")
	}
	return text, staged, nil
}
