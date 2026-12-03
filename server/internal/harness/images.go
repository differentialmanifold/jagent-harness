package harness

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

func validateImages(images []imageRef) error {
	if len(images) > 4 {
		return invalid("At most four images are allowed")
	}
	size := 0
	for i := range images {
		img := &images[i]
		header, data, ok := strings.Cut(strings.TrimSpace(img.URL), ",")
		header = strings.ToLower(header)
		media := strings.TrimSuffix(strings.TrimPrefix(header, "data:"), ";base64")
		if !ok || header != "data:"+media+";base64" || !slices.Contains([]string{"image/jpeg", "image/png", "image/gif", "image/webp"}, media) || img.Type != "" && !strings.EqualFold(img.Type, media) {
			return invalid("Invalid image data URL")
		}
		if len(data) > base64.StdEncoding.EncodedLen(10<<20) {
			return invalid("An image exceeds 10 MiB")
		}
		decoded, err := base64.StdEncoding.DecodeString(data)
		if err != nil || len(decoded) == 0 || len(decoded) > 10<<20 || http.DetectContentType(decoded) != media {
			return invalid("Image does not match its declared format")
		}
		size += len(decoded)
		if size > 20<<20 {
			return invalid("Images exceed 20 MiB")
		}
		img.Type = media
		img.URL = header + "," + data
		img.Name = strings.TrimSpace(img.Name)
		img.Detail = strings.ToLower(strings.TrimSpace(img.Detail))
		if img.Name == "" {
			ext := strings.TrimPrefix(media, "image/")
			if ext == "jpeg" {
				ext = "jpg"
			}
			img.Name = fmt.Sprintf("image-%d.%s", i+1, ext)
		}
		if len([]rune(img.Name)) > 255 || !slices.Contains([]string{"", "low", "high", "auto"}, img.Detail) {
			return invalid("Invalid image name or detail")
		}
	}
	return nil
}
func imageIDs(id string, images []imageRef) []string {
	refs := make([]string, 0, len(images))
	for i := range images {
		refs = append(refs, id+":"+strconv.Itoa(i+1))
	}
	return refs
}
func resolveImages(ctx context.Context, db reader, owner, session string, ids []string) ([]imageRef, error) {
	if len(ids) > 4 {
		return nil, invalid("At most four attachment references are allowed")
	}
	out := []imageRef{}
	for i, ref := range ids {
		mid, index, ok := strings.Cut(ref, ":")
		n, err := strconv.Atoi(index)
		if !ok || err != nil || n < 1 || n > 4 || !identifier.MatchString(mid) || slices.Contains(ids[:i], ref) {
			return nil, invalid("Invalid image attachment reference")
		}
		var raw string
		var images []imageRef
		err = db.QueryRowContext(ctx, "SELECT images FROM harness_message_images WHERE owner=$1 AND session=$2 AND id=$3", owner, session, mid).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, invalid("Image is unavailable in this session")
		}
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &images); err != nil {
			return nil, err
		}
		if n > len(images) {
			return nil, invalid("Image attachment not found")
		}
		out = append(out, images[n-1])
	}
	return out, validateImages(out)
}
func (s *Server) imageModel(ctx context.Context, owner, requested string, vision bool) (string, error) {
	if !vision && requested == "" {
		return "", nil
	}
	cat, err := s.catalog(ctx, owner)
	if err != nil {
		return "", err
	}
	if requested != "" {
		var matches []profile
		for _, p := range cat.Models {
			if p.ID == requested {
				matches = []profile{p}
				break
			}
			if strings.EqualFold(p.Name, requested) {
				matches = append(matches, p)
			}
		}
		if len(matches) != 1 || !matches[0].Enabled {
			return "", invalid("Unknown, disabled or ambiguous model")
		}
		if vision && !slices.Contains(matches[0].Inputs, "image") {
			return "", invalid("Requested model cannot inspect images")
		}
		return matches[0].ID, nil
	}
	for _, p := range cat.Models {
		if p.Enabled && p.ID == cat.Default && slices.Contains(p.Inputs, "image") {
			return p.ID, nil
		}
	}
	for _, p := range cat.Models {
		if p.Enabled && slices.Contains(p.Inputs, "image") {
			return p.ID, nil
		}
	}
	return "", invalid("Select an enabled image-capable model for visual inspection")
}
func (s *Server) replyImages(ctx context.Context, owner string, j job, msg *model.Message) ([]imageRef, error) {
	var envelope struct {
		Reply *string  `json:"userReply"`
		IDs   []string `json:"attachmentIds"`
	}
	raw := strings.TrimSpace(messageText(*msg))
	if strings.HasPrefix(raw, "\x60\x60\x60") {
		_, raw, _ = strings.Cut(raw, "\n")
		raw = strings.TrimSpace(strings.TrimSuffix(raw, "\x60\x60\x60"))
	}
	if json.Unmarshal([]byte(raw), &envelope) == nil && envelope.IDs != nil && envelope.Reply != nil {
		images, err := resolveImages(ctx, s.db, owner, j.Request.Session, envelope.IDs)
		if err != nil {
			return nil, err
		}
		msg.Content = *envelope.Reply
		if len(images) > 0 {
			return images, nil
		}
	}
	var selected string
	err := s.db.QueryRowContext(ctx, "SELECT images FROM harness_selected_images WHERE owner=$1 AND run=$2", owner, j.Request.Run).Scan(&selected)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var images []imageRef
	err = json.Unmarshal([]byte(selected), &images)
	return images, err
}
func visualMessage(text string, images []imageRef) model.Message {
	parts := []obj{{"type": "text", "text": text}}
	for _, img := range images {
		detail := obj{"url": img.URL}
		if img.Detail != "" {
			detail["detail"] = img.Detail
		}
		parts = append(parts, obj{"type": "image_url", "image_url": detail})
	}
	return model.Message{Role: "user", Content: parts}
}
