package telegram

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSendMessageAndAPIError(t *testing.T) {
	var gotPath string
	var payload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode: %v", err)
		}
		io.WriteString(w, `{"ok":true,"result":{"message_id":1,"chat":{"id":42}}}`)
	}))
	defer srv.Close()

	bot := NewBot("TOKEN", srv.URL+"/")
	if err := bot.SendMessage(context.Background(), 42, "<b>hi</b>", 7); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if gotPath != "/botTOKEN/sendMessage" {
		t.Fatalf("path=%q", gotPath)
	}
	if payload["chat_id"] != float64(42) || payload["text"] != "<b>hi</b>" || payload["parse_mode"] != "HTML" ||
		payload["disable_web_page_preview"] != true || payload["reply_to_message_id"] != float64(7) {
		t.Fatalf("unexpected payload: %+v", payload)
	}

	// error response
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
	}))
	defer srv2.Close()
	err := NewBot("TOKEN", srv2.URL).SendMessage(context.Background(), 1, "x", 0)
	if err == nil || !strings.Contains(err.Error(), "chat not found") {
		t.Fatalf("expected API error, got %v", err)
	}
}

func TestSendMessageMarkupEditAndAnswerCallback(t *testing.T) {
	var lastPath string
	var lastPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		lastPayload = nil
		_ = json.NewDecoder(r.Body).Decode(&lastPayload)
		io.WriteString(w, `{"ok":true,"result":{"message_id":1,"chat":{"id":42}}}`)
	}))
	defer srv.Close()
	bot := NewBot("TOKEN", srv.URL)
	ctx := context.Background()
	markup := `{"inline_keyboard":[[{"text":"⚙️ 设置","callback_data":"set:open"}]]}`

	if err := bot.SendMessageMarkup(ctx, 42, "<b>panel</b>", 3, markup); err != nil {
		t.Fatalf("SendMessageMarkup: %v", err)
	}
	if lastPath != "/botTOKEN/sendMessage" || lastPayload["text"] != "<b>panel</b>" ||
		lastPayload["reply_to_message_id"] != float64(3) || lastPayload["parse_mode"] != "HTML" {
		t.Fatalf("sendMessage markup payload: path=%q payload=%+v", lastPath, lastPayload)
	}
	rm, ok := lastPayload["reply_markup"].(map[string]any)
	if !ok {
		t.Fatalf("reply_markup not object: %T %+v", lastPayload["reply_markup"], lastPayload)
	}
	kb, _ := rm["inline_keyboard"].([]any)
	if len(kb) != 1 {
		t.Fatalf("inline_keyboard=%+v", rm)
	}

	if err := bot.EditMessageText(ctx, 42, 77, "new text", markup); err != nil {
		t.Fatalf("EditMessageText: %v", err)
	}
	if lastPath != "/botTOKEN/editMessageText" || lastPayload["message_id"] != float64(77) ||
		lastPayload["text"] != "new text" || lastPayload["reply_markup"] == nil {
		t.Fatalf("editMessageText payload: path=%q payload=%+v", lastPath, lastPayload)
	}

	if err := bot.AnswerCallbackQuery(ctx, "cb-1"); err != nil {
		t.Fatalf("AnswerCallbackQuery: %v", err)
	}
	if lastPath != "/botTOKEN/answerCallbackQuery" || lastPayload["callback_query_id"] != "cb-1" {
		t.Fatalf("answerCallbackQuery payload: path=%q payload=%+v", lastPath, lastPayload)
	}
}

func TestGetUpdatesParsesCallbackQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"ok":true,"result":[{"update_id":11,"callback_query":{"id":"cb1","from":{"id":42,"first_name":"A"},"message":{"message_id":7,"chat":{"id":42,"type":"private"}},"data":"set:num:2"}}]}`)
	}))
	defer srv.Close()
	updates, err := NewBot("TOKEN", srv.URL).GetUpdates(context.Background(), 0, 1)
	if err != nil {
		t.Fatalf("GetUpdates: %v", err)
	}
	if len(updates) != 1 || updates[0].CallbackQuery == nil {
		t.Fatalf("updates=%+v", updates)
	}
	cq := updates[0].CallbackQuery
	if cq.ID != "cb1" || cq.From == nil || cq.From.ID != 42 || cq.Message == nil ||
		cq.Message.MessageID != 7 || cq.Message.Chat.ID != 42 || cq.Data != "set:num:2" {
		t.Fatalf("callback query=%+v", cq)
	}
}

func TestSendPhotoMultipart(t *testing.T) {
	dir := t.TempDir()
	photo := filepath.Join(dir, "page.jpg")
	data := []byte("fake-jpeg-data")
	if err := os.WriteFile(photo, data, 0o644); err != nil {
		t.Fatal(err)
	}
	var gotChat, gotCaption, gotParseMode, gotFilename, gotContentType string
	var gotBytes []byte
	var gotContentLength int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/botTOKEN/sendPhoto" {
			t.Errorf("path=%q", r.URL.Path)
		}
		gotContentLength = r.ContentLength
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
		}
		gotChat = r.FormValue("chat_id")
		gotCaption = r.FormValue("caption")
		gotParseMode = r.FormValue("parse_mode")
		file, hdr, err := r.FormFile("photo")
		if err != nil {
			t.Errorf("FormFile: %v", err)
		} else {
			defer file.Close()
			gotFilename = hdr.Filename
			gotContentType = hdr.Header.Get("Content-Type")
			gotBytes, _ = io.ReadAll(file)
		}
		io.WriteString(w, `{"ok":true,"result":{"message_id":2,"chat":{"id":42}}}`)
	}))
	defer srv.Close()

	msgID, err := NewBot("TOKEN", srv.URL).SendPhoto(context.Background(), 42, photo, "<b>cap</b>", 0)
	if err != nil {
		t.Fatalf("SendPhoto: %v", err)
	}
	if msgID != 2 {
		t.Fatalf("SendPhoto message id=%d want 2", msgID)
	}
	if gotContentLength <= 0 {
		t.Fatalf("multipart upload should set positive Content-Length, got %d", gotContentLength)
	}
	if gotChat != "42" || gotCaption != "<b>cap</b>" || gotParseMode != "HTML" ||
		gotFilename != "page.jpg" || gotContentType != "image/jpeg" || string(gotBytes) != string(data) {
		t.Fatalf("unexpected multipart: chat=%q caption=%q parse=%q file=%q ct=%q bytes=%q",
			gotChat, gotCaption, gotParseMode, gotFilename, gotContentType, gotBytes)
	}
}

func TestSendDocumentWithoutCaption(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "orig.png")
	if err := os.WriteFile(doc, []byte("png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	var gotChat, gotFilename, gotContentType string
	var hasCaption, hasParseMode bool
	var gotBytes []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/botTOKEN/sendDocument" {
			t.Errorf("path=%q", r.URL.Path)
		}
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
		}
		gotChat = r.FormValue("chat_id")
		_, hasCaption = r.MultipartForm.Value["caption"]
		_, hasParseMode = r.MultipartForm.Value["parse_mode"]
		file, hdr, err := r.FormFile("document")
		if err != nil {
			t.Errorf("FormFile: %v", err)
		} else {
			defer file.Close()
			gotFilename = hdr.Filename
			gotContentType = hdr.Header.Get("Content-Type")
			gotBytes, _ = io.ReadAll(file)
		}
		io.WriteString(w, `{"ok":true,"result":{"message_id":3,"chat":{"id":42}}}`)
	}))
	defer srv.Close()

	msgID, err := NewBot("TOKEN", srv.URL).SendDocument(context.Background(), 42, doc, "12345_p1.png", "", 0)
	if err != nil {
		t.Fatalf("SendDocument: %v", err)
	}
	if msgID != 3 {
		t.Fatalf("SendDocument message id=%d want 3", msgID)
	}
	if gotChat != "42" || gotFilename != "12345_p1.png" || gotContentType != "image/png" ||
		string(gotBytes) != "png-bytes" || hasCaption || hasParseMode {
		t.Fatalf("unexpected document multipart: chat=%q file=%q ct=%q caption=%v parse=%v bytes=%q",
			gotChat, gotFilename, gotContentType, hasCaption, hasParseMode, gotBytes)
	}
}

func TestGetUpdatesAndSetMyCommands(t *testing.T) {
	var gotOffset, gotTimeout, gotCommands string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/botTOKEN/getUpdates":
			gotOffset = r.URL.Query().Get("offset")
			gotTimeout = r.URL.Query().Get("timeout")
			io.WriteString(w, `{"ok":true,"result":[{"update_id":10,"message":{"message_id":5,"from":{"id":42,"first_name":"A"},"chat":{"id":42,"type":"private"},"text":"/pick 风景"}}]}`)
		case "/botTOKEN/setMyCommands":
			var p struct {
				Commands []BotCommand `json:"commands"`
			}
			_ = json.NewDecoder(r.Body).Decode(&p)
			b, _ := json.Marshal(p.Commands)
			gotCommands = string(b)
			io.WriteString(w, `{"ok":true,"result":true}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	bot := NewBot("TOKEN", srv.URL)
	updates, err := bot.GetUpdates(context.Background(), 9, 30)
	if err != nil {
		t.Fatalf("GetUpdates: %v", err)
	}
	if gotOffset != "9" || gotTimeout != "30" {
		t.Fatalf("offset=%q timeout=%q", gotOffset, gotTimeout)
	}
	if len(updates) != 1 || updates[0].UpdateID != 10 || updates[0].Message == nil ||
		updates[0].Message.From == nil || updates[0].Message.From.ID != 42 || updates[0].Message.Text != "/pick 风景" {
		t.Fatalf("unexpected updates: %+v", updates)
	}

	if err := bot.SetMyCommands(context.Background(), []BotCommand{{Command: "pick", Description: "抽图"}}); err != nil {
		t.Fatalf("SetMyCommands: %v", err)
	}
	if !strings.Contains(gotCommands, `{"command":"pick","description":"抽图"}`) {
		t.Fatalf("commands payload=%q", gotCommands)
	}
}

func TestSendAlbumMultipart(t *testing.T) {
	dir := t.TempDir()
	p1 := filepath.Join(dir, "p1.jpg")
	p2 := filepath.Join(dir, "p2.png")
	if err := os.WriteFile(p1, []byte("jpg-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, []byte("png-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	var gotChat, gotMedia string
	var gotFiles = map[string]string{}
	var gotNames = map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/botTOKEN/sendMediaGroup" {
			t.Errorf("path=%q", r.URL.Path)
		}
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
		}
		gotChat = r.FormValue("chat_id")
		gotMedia = r.FormValue("media")
		for _, field := range []string{"file0", "file1"} {
			file, hdr, err := r.FormFile(field)
			if err != nil {
				t.Errorf("FormFile(%s): %v", field, err)
				continue
			}
			b, _ := io.ReadAll(file)
			file.Close()
			gotFiles[field] = string(b)
			gotNames[field] = hdr.Filename
		}
		io.WriteString(w, `{"ok":true,"result":[{"message_id":77,"chat":{"id":42}},{"message_id":78,"chat":{"id":42}}]}`)
	}))
	defer srv.Close()

	bot := NewBot("TOKEN", srv.URL)
	msgID, err := bot.SendAlbum(context.Background(), 42, []AlbumItem{
		{Kind: "photo", FilePath: p1},
		{Kind: "photo", FilePath: p2},
	}, "<b>album cap</b>", 5)
	if err != nil {
		t.Fatalf("SendAlbum: %v", err)
	}
	if msgID != 77 {
		t.Fatalf("SendAlbum first message id=%d want 77", msgID)
	}
	if gotChat != "42" {
		t.Fatalf("chat_id=%q", gotChat)
	}
	var media []map[string]any
	if err := json.Unmarshal([]byte(gotMedia), &media); err != nil {
		t.Fatalf("media json: %v (%q)", err, gotMedia)
	}
	if len(media) != 2 || media[0]["type"] != "photo" || media[0]["media"] != "attach://file0" ||
		media[1]["media"] != "attach://file1" || media[0]["caption"] != "<b>album cap</b>" ||
		media[0]["parse_mode"] != "HTML" || media[1]["caption"] != nil {
		t.Fatalf("unexpected media payload: %+v", media)
	}
	if gotFiles["file0"] != "jpg-data" || gotFiles["file1"] != "png-data" ||
		gotNames["file0"] != "p1.jpg" || gotNames["file1"] != "p2.png" {
		t.Fatalf("unexpected files=%v names=%v", gotFiles, gotNames)
	}

	// document album uses explicit filenames and document type
	var docMedia string
	docNames := map[string]string{}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(16 << 20)
		docMedia = r.FormValue("media")
		for _, field := range []string{"file0", "file1"} {
			_, hdr, err := r.FormFile(field)
			if err == nil {
				docNames[field] = hdr.Filename
			}
		}
		io.WriteString(w, `{"ok":true,"result":[{"message_id":88}]}`)
	}))
	defer srv2.Close()
	_, err = NewBot("TOKEN", srv2.URL).SendAlbum(context.Background(), 42, []AlbumItem{
		{Kind: "document", FilePath: p1, FileName: "10_p1.jpg"},
		{Kind: "document", FilePath: p2, FileName: "10_p2.png"},
	}, "", 0)
	if err != nil {
		t.Fatalf("document SendAlbum: %v", err)
	}
	if !strings.Contains(docMedia, `"type":"document"`) || !strings.Contains(docMedia, `"attach://file1"`) ||
		docNames["file0"] != "10_p1.jpg" || docNames["file1"] != "10_p2.png" {
		t.Fatalf("document album media=%q names=%v", docMedia, docNames)
	}

	// validation
	if _, err := bot.SendAlbum(context.Background(), 42, []AlbumItem{{Kind: "photo", FilePath: p1}}, "", 0); err == nil {
		t.Fatal("single item album should be rejected")
	}
	if _, err := bot.SendAlbum(context.Background(), 42, []AlbumItem{
		{Kind: "photo", FilePath: p1}, {Kind: "document", FilePath: p2},
	}, "", 0); err == nil {
		t.Fatal("mixed album should be rejected")
	}
}
func TestSendPhotoMissingFile(t *testing.T) {
	_, err := NewBot("TOKEN", "http://127.0.0.1:1").SendPhoto(context.Background(), 1, filepath.Join(t.TempDir(), "missing.jpg"), "", 0)
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestSendAndEditRichMessage(t *testing.T) {
	var lastPath string
	var lastPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		lastPayload = nil
		_ = json.NewDecoder(r.Body).Decode(&lastPayload)
		io.WriteString(w, `{"ok":true,"result":{"message_id":55,"chat":{"id":42}}}`)
	}))
	defer srv.Close()
	bot := NewBot("TOKEN", srv.URL)
	ctx := context.Background()
	html := `<h4>Title</h4><tg-button-row><tg-button type="callback_data" data="pick:again">reroll</tg-button></tg-button-row>`

	id, err := bot.SendRichMessage(ctx, 42, html, 9, "")
	if err != nil || id != 55 {
		t.Fatalf("SendRichMessage id=%d err=%v", id, err)
	}
	if lastPath != "/botTOKEN/sendRichMessage" || lastPayload["chat_id"] != float64(42) {
		t.Fatalf("sendRichMessage path=%q payload=%+v", lastPath, lastPayload)
	}
	rm, ok := lastPayload["rich_message"].(map[string]any)
	if !ok || rm["html"] != html {
		t.Fatalf("rich_message=%+v", lastPayload["rich_message"])
	}
	rp, ok := lastPayload["reply_parameters"].(map[string]any)
	if !ok || rp["message_id"] != float64(9) {
		t.Fatalf("reply_parameters=%+v", lastPayload["reply_parameters"])
	}
	if err := bot.EditRichMessageText(ctx, 42, 55, "<p>updated</p>", ""); err != nil {
		t.Fatalf("EditRichMessageText: %v", err)
	}
	if lastPath != "/botTOKEN/editMessageText" || lastPayload["message_id"] != float64(55) {
		t.Fatalf("edit rich path=%q payload=%+v", lastPath, lastPayload)
	}
	rm, ok = lastPayload["rich_message"].(map[string]any)
	if !ok || rm["html"] != "<p>updated</p>" {
		t.Fatalf("edit rich_message=%+v", lastPayload["rich_message"])
	}
	if _, exists := lastPayload["text"]; exists {
		t.Fatalf("edit rich must not send text: %+v", lastPayload)
	}
}
