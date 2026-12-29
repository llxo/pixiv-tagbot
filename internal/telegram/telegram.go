package telegram

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// User represents a Telegram user.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username,omitempty"`
}

// Chat represents a Telegram chat.
type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type,omitempty"`
}

// Message represents an incoming Telegram message.
type Message struct {
	MessageID          int64          `json:"message_id"`
	From               *User          `json:"from,omitempty"`
	Chat               Chat           `json:"chat"`
	Text               string         `json:"text,omitempty"`
	IsAutomaticForward bool           `json:"is_automatic_forward,omitempty"`
	ForwardOrigin      *MessageOrigin `json:"forward_origin,omitempty"`
}

// MessageOrigin describes where a forwarded/automatic-forwarded message came from.
type MessageOrigin struct {
	Type      string `json:"type"`
	MessageID int64  `json:"message_id,omitempty"`
	Chat      *Chat  `json:"chat,omitempty"`
}

// CallbackQuery represents a press on an inline keyboard button.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    *User    `json:"from,omitempty"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data,omitempty"`
}

// Update represents one getUpdates result.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message,omitempty"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
}

// BotCommand is one entry for setMyCommands.
type BotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

// APIError is a non-OK Telegram Bot API response.
type APIError struct {
	Code        int
	Description string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Telegram API error (%d): %s", e.Code, e.Description)
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
	ErrorCode   int             `json:"error_code"`
}

// Bot is a lightweight Telegram Bot API client using only the standard library.
type Bot struct {
	token   string
	baseURL string
	client  *http.Client
}

// NewBot creates a Bot client. baseURL defaults to https://api.telegram.org.
func NewBot(token, baseURL string) *Bot {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	return &Bot{
		token:   token,
		baseURL: base,
		client:  &http.Client{Timeout: 60 * time.Second},
	}
}

func (b *Bot) methodURL(method string) string {
	return fmt.Sprintf("%s/bot%s/%s", b.baseURL, b.token, method)
}

func parseResponse(data []byte, status int, out any) error {
	var ar apiResponse
	if err := json.Unmarshal(data, &ar); err != nil {
		if status >= 400 {
			return &APIError{Code: status, Description: strings.TrimSpace(string(data))}
		}
		return fmt.Errorf("parse Telegram response: %w", err)
	}
	if !ar.OK {
		code := ar.ErrorCode
		if code == 0 {
			code = status
		}
		return &APIError{Code: code, Description: ar.Description}
	}
	if out != nil && len(ar.Result) > 0 {
		if err := json.Unmarshal(ar.Result, out); err != nil {
			return fmt.Errorf("parse Telegram result: %w", err)
		}
	}
	return nil
}

func (b *Bot) postJSON(ctx context.Context, method string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.methodURL(method), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("Telegram request failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("read Telegram response: %w", err)
	}
	return parseResponse(data, resp.StatusCode, out)
}

// ChatUsername returns the public username of a chat, if any.
func (b *Bot) ChatUsername(ctx context.Context, chatID int64) (string, error) {
	var res struct {
		Username string `json:"username"`
	}
	if err := b.postJSON(ctx, "getChat", map[string]any{"chat_id": chatID}, &res); err != nil {
		return "", err
	}
	return res.Username, nil
}

// GetUpdates long-polls for incoming updates.
func (b *Bot) GetUpdates(ctx context.Context, offset int64, pollTimeout int) ([]Update, error) {
	q := url.Values{}
	q.Set("offset", strconv.FormatInt(offset, 10))
	q.Set("timeout", strconv.Itoa(pollTimeout))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.methodURL("getUpdates")+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: time.Duration(pollTimeout+15) * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Telegram getUpdates request failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read Telegram getUpdates response: %w", err)
	}
	var updates []Update
	if err := parseResponse(data, resp.StatusCode, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

// SendMessage sends an HTML-formatted text message.
func (b *Bot) SendMessage(ctx context.Context, chatID int64, text string, replyTo int64) error {
	return b.SendMessageMarkup(ctx, chatID, text, replyTo, "")
}

// SendMessageMarkup sends an HTML-formatted message with an optional
// reply_markup JSON document (inline keyboard or reply keyboard).
func (b *Bot) SendMessageMarkup(ctx context.Context, chatID int64, text string, replyTo int64, replyMarkup string) error {
	payload := map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if replyTo > 0 {
		payload["reply_to_message_id"] = replyTo
	}
	if strings.TrimSpace(replyMarkup) != "" {
		payload["reply_markup"] = json.RawMessage(replyMarkup)
	}
	return b.postJSON(ctx, "sendMessage", payload, nil)
}

// SendRichMessage sends a Rich HTML message and returns its message id.
func (b *Bot) SendRichMessage(ctx context.Context, chatID int64, html string, replyTo int64, replyMarkup string) (int64, error) {
	payload := map[string]any{
		"chat_id":      chatID,
		"rich_message": map[string]any{"html": html},
	}
	if replyTo > 0 {
		payload["reply_parameters"] = map[string]any{"message_id": replyTo}
	}
	if strings.TrimSpace(replyMarkup) != "" {
		payload["reply_markup"] = json.RawMessage(replyMarkup)
	}
	var msg Message
	err := b.postJSON(ctx, "sendRichMessage", payload, &msg)
	return msg.MessageID, err
}

// EditRichMessageText replaces the content of a rich message using editMessageText.
func (b *Bot) EditRichMessageText(ctx context.Context, chatID, messageID int64, html, replyMarkup string) error {
	payload := map[string]any{
		"chat_id":      chatID,
		"message_id":   messageID,
		"rich_message": map[string]any{"html": html},
	}
	if strings.TrimSpace(replyMarkup) != "" {
		payload["reply_markup"] = json.RawMessage(replyMarkup)
	}
	return b.postJSON(ctx, "editMessageText", payload, nil)
}

// EditMessageText edits an existing message's HTML text and optional reply_markup.
func (b *Bot) EditMessageText(ctx context.Context, chatID, messageID int64, text, replyMarkup string) error {
	payload := map[string]any{
		"chat_id":                  chatID,
		"message_id":               messageID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if strings.TrimSpace(replyMarkup) != "" {
		payload["reply_markup"] = json.RawMessage(replyMarkup)
	}
	return b.postJSON(ctx, "editMessageText", payload, nil)
}

// AnswerCallbackQuery acknowledges a callback query so the client stops the loading spinner.
func (b *Bot) AnswerCallbackQuery(ctx context.Context, callbackID string) error {
	if strings.TrimSpace(callbackID) == "" {
		return nil
	}
	return b.postJSON(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": callbackID}, nil)
}

// SendPhoto uploads a compressed photo with an HTML caption and returns its message id.
func (b *Bot) SendPhoto(ctx context.Context, chatID int64, photoPath, caption string, replyTo int64) (int64, error) {
	fields := map[string]string{"chat_id": strconv.FormatInt(chatID, 10)}
	if caption != "" {
		fields["caption"] = caption
		fields["parse_mode"] = "HTML"
	}
	if replyTo > 0 {
		fields["reply_to_message_id"] = strconv.FormatInt(replyTo, 10)
	}
	var msg Message
	err := b.postMultipartFiles(ctx, "sendPhoto", fields, []uploadFile{{Field: "photo", Path: photoPath, FileName: filepath.Base(photoPath)}}, &msg)
	return msg.MessageID, err
}

// SendDocument uploads a file as a document with an optional HTML caption and returns its message id.
func (b *Bot) SendDocument(ctx context.Context, chatID int64, filePath, fileName, caption string, replyTo int64) (int64, error) {
	if strings.TrimSpace(fileName) == "" {
		fileName = filepath.Base(filePath)
	}
	fields := map[string]string{"chat_id": strconv.FormatInt(chatID, 10)}
	if caption != "" {
		fields["caption"] = caption
		fields["parse_mode"] = "HTML"
	}
	if replyTo > 0 {
		fields["reply_to_message_id"] = strconv.FormatInt(replyTo, 10)
	}
	var msg Message
	err := b.postMultipartFiles(ctx, "sendDocument", fields, []uploadFile{{Field: "document", Path: filePath, FileName: fileName}}, &msg)
	return msg.MessageID, err
}

// AlbumItem is one photo or document in a media group album.
type AlbumItem struct {
	Kind     string // photo | document
	FilePath string
	FileName string
}

// SendAlbum uploads a homogeneous media group (2-10 photos or documents).
// caption is attached to the first item only; returns the first message id.
func (b *Bot) SendAlbum(ctx context.Context, chatID int64, items []AlbumItem, caption string, replyTo int64) (int64, error) {
	if len(items) < 2 || len(items) > 10 {
		return 0, fmt.Errorf("media group must contain 2-10 items, got %d", len(items))
	}
	kind := items[0].Kind
	if kind != "photo" && kind != "document" {
		return 0, fmt.Errorf("invalid media group kind %q", kind)
	}
	type inputMedia struct {
		Type      string `json:"type"`
		Media     string `json:"media"`
		Caption   string `json:"caption,omitempty"`
		ParseMode string `json:"parse_mode,omitempty"`
	}
	medias := make([]inputMedia, len(items))
	files := make([]uploadFile, len(items))
	for i, item := range items {
		if item.Kind != kind {
			return 0, fmt.Errorf("media group cannot mix photo and document")
		}
		medias[i] = inputMedia{Type: kind, Media: fmt.Sprintf("attach://file%d", i)}
		if i == 0 && caption != "" {
			medias[i].Caption = caption
			medias[i].ParseMode = "HTML"
		}
		name := item.FileName
		if strings.TrimSpace(name) == "" {
			name = filepath.Base(item.FilePath)
		}
		files[i] = uploadFile{Field: fmt.Sprintf("file%d", i), Path: item.FilePath, FileName: name}
	}
	mediaJSON, err := json.Marshal(medias)
	if err != nil {
		return 0, fmt.Errorf("marshal media: %w", err)
	}
	fields := map[string]string{
		"chat_id": strconv.FormatInt(chatID, 10),
		"media":   string(mediaJSON),
	}
	if replyTo > 0 {
		fields["reply_to_message_id"] = strconv.FormatInt(replyTo, 10)
	}
	var msgs []Message
	if err := b.postMultipartFiles(ctx, "sendMediaGroup", fields, files, &msgs); err != nil {
		return 0, err
	}
	if len(msgs) == 0 {
		return 0, errors.New("Telegram sendMediaGroup returned no messages")
	}
	return msgs[0].MessageID, nil
}

// SetMyCommands registers the bot command list.
func (b *Bot) SetMyCommands(ctx context.Context, commands []BotCommand) error {
	return b.postJSON(ctx, "setMyCommands", map[string]any{"commands": commands}, nil)
}

func detectContentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".mp4":
		return "video/mp4"
	default:
		return "application/octet-stream"
	}
}

type uploadFile struct {
	Field    string
	Path     string
	FileName string
}

func randomBoundary() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("----PixivTagbotBoundary%d", time.Now().UnixNano())
	}
	return "----PixivTagbotBoundary" + hex.EncodeToString(b[:])
}

type streamPart struct {
	prefix    string
	fileIndex int // -1 for pure text part
	suffix    string
}

// postMultipartFiles streams multipart/form-data from disk with a precomputed
// Content-Length.
func (b *Bot) postMultipartFiles(ctx context.Context, method string, fields map[string]string, files []uploadFile, out any) error {
	opened := make([]*os.File, 0, len(files))
	defer func() {
		for _, f := range opened {
			f.Close()
		}
	}()
	for _, uf := range files {
		f, err := os.Open(uf.Path)
		if err != nil {
			return fmt.Errorf("open upload file: %w", err)
		}
		opened = append(opened, f)
	}

	boundary := randomBoundary()
	var parts []streamPart
	var totalSize int64

	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		header := fmt.Sprintf("--%s\r\nContent-Disposition: form-data; name=%q\r\n\r\n%s\r\n", boundary, k, fields[k])
		parts = append(parts, streamPart{prefix: header, fileIndex: -1})
		totalSize += int64(len(header))
	}
	for i, uf := range files {
		info, err := opened[i].Stat()
		if err != nil {
			return fmt.Errorf("read upload file info: %w", err)
		}
		name := uf.FileName
		if strings.TrimSpace(name) == "" {
			name = filepath.Base(uf.Path)
		}
		header := fmt.Sprintf("--%s\r\nContent-Disposition: form-data; name=%q; filename=%q\r\nContent-Type: %s\r\n\r\n",
			boundary, uf.Field, name, detectContentType(uf.Path))
		const footer = "\r\n"
		parts = append(parts, streamPart{prefix: header, fileIndex: i, suffix: footer})
		totalSize += int64(len(header)) + info.Size() + int64(len(footer))
	}
	closing := fmt.Sprintf("--%s--\r\n", boundary)
	parts = append(parts, streamPart{prefix: closing, fileIndex: -1})
	totalSize += int64(len(closing))

	pr, pw := io.Pipe()
	writeErr := make(chan error, 1)
	go func() {
		var werr error
		for _, part := range parts {
			if part.prefix != "" {
				if _, werr = io.WriteString(pw, part.prefix); werr != nil {
					break
				}
			}
			if part.fileIndex >= 0 {
				if _, werr = io.Copy(pw, opened[part.fileIndex]); werr != nil {
					break
				}
			}
			if part.suffix != "" {
				if _, werr = io.WriteString(pw, part.suffix); werr != nil {
					break
				}
			}
		}
		if werr != nil {
			pw.CloseWithError(werr)
		} else {
			pw.Close()
		}
		writeErr <- werr
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.methodURL(method), pr)
	if err != nil {
		pr.CloseWithError(err)
		<-writeErr
		return err
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	req.ContentLength = totalSize

	resp, err := b.client.Do(req)
	if err != nil {
		pr.CloseWithError(err)
		<-writeErr
		return fmt.Errorf("Telegram upload request failed: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	pr.Close()
	werr := <-writeErr
	if werr != nil {
		return fmt.Errorf("upload file failed: %w", werr)
	}
	if readErr != nil {
		return fmt.Errorf("read Telegram response: %w", readErr)
	}
	return parseResponse(data, resp.StatusCode, out)
}
