package harness

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
)

func validateImages(images []imageRef) error {
	return validateImageBudget(images, 0)
}
func validateImageBudget(images []imageRef, size int) error {
	if len(images) > 4 {
		return invalid("At most four images are allowed")
	}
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
			return invalid("Attachments exceed 20 MiB")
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

func (m contextMessage) attachmentText() string {
	text := messageText(m.Message)
	for i, id := range imageIDs(m.id, m.images) {
		text += "\nImage attachment " + id + ": " + m.images[i].Name
	}
	return text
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

func imageFallbackNotice(status model.HTTPError) model.Message {
	return model.Message{Role: "system", Content: fmt.Sprintf(
		"Images are omitted for the rest of this run because the provider returned HTTP %d on an earlier request with images. You have only attachment references. Do not claim to have inspected the images.", status)}
}

func imageRejection(err error, recent []contextMessage) model.HTTPError {
	var status model.HTTPError
	if !errors.As(err, &status) || (status != http.StatusBadRequest && status != http.StatusUnprocessableEntity) {
		return 0
	}
	for _, m := range recent {
		if len(m.images) > 0 && !m.OmitImages {
			return status
		}
	}
	return 0
}

// Repeat the excluded input as a new turn, preserving its original memory
// snapshot and attachment IDs. Completed tool calls stay in the previous turn.
func retryInput(ctx context.Context, tx *sql.Tx, owner string, j job, failed, turn string, recent []contextMessage) error {
	replayed := false
	for _, m := range recent {
		if m.turn != failed || m.Role != "user" {
			continue
		}
		shown := messageText(m.Message)
		if shown == "" {
			shown = "Continue without images."
		}
		m.Content = m.attachmentText()
		if err := recordMessage(ctx, tx, owner, j, turn, m, obj{"content": shown}); err != nil {
			return err
		}
		replayed = true
	}
	if replayed {
		return nil
	}
	return record(ctx, tx, owner, j, turn, model.Message{Role: "user", Content: "Continue from the interrupted response using the results already available. Do not repeat completed tool operations."}, nil)
}

// Earlier turns and tool results are still valid. Keep their text and the
// original files, but don't send the rejected images again on the next run.
func saveImageFallback(ctx context.Context, tx *sql.Tx, owner string, j job, cfg model.Config, recent []contextMessage) error {
	for _, m := range recent {
		if len(m.images) == 0 || m.OmitImages {
			continue
		}
		m.OmitImages = true
		if _, err := tx.ExecContext(ctx, "UPDATE harness_messages SET body=$1 WHERE owner=$2 AND session=$3 AND id=$4", jsonString(m), owner, j.Request.Session, m.id); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "UPDATE harness_run_models SET config=$1 WHERE owner=$2 AND id=$3", jsonString(cfg), owner, j.Request.Run)
	return err
}
