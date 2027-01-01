package main

import (
	"encoding/json"
	"log/slog"
	"strconv"
	"time"

	tele "gopkg.in/telebot.v4"
)

// backoffPoller keeps the original logging and exponential backoff behavior
// around getUpdates, using telebot's Bot.Raw for transport.
type backoffPoller struct {
	logger  *slog.Logger
	timeout time.Duration
}

func (p *backoffPoller) Poll(b *tele.Bot, updates chan tele.Update, stop chan struct{}) {
	offset := 0
	backoff := time.Second
	for {
		select {
		case <-stop:
			return
		default:
		}

		data, err := b.Raw("getUpdates", map[string]string{
			"offset":  strconv.Itoa(offset),
			"timeout": strconv.Itoa(int(p.timeout / time.Second)),
		})
		if err != nil {
			select {
			case <-stop:
				return
			default:
			}
			p.logger.Error("telegram polling failed", "err", err, "retry_in", backoff.String())
			timer := time.NewTimer(backoff)
			select {
			case <-stop:
				timer.Stop()
				return
			case <-timer.C:
			}
			if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
			continue
		}
		backoff = time.Second

		var resp struct {
			Result []tele.Update
		}
		if err := json.Unmarshal(data, &resp); err != nil {
			p.logger.Error("failed to parse telegram updates", "err", err)
			continue
		}
		for _, u := range resp.Result {
			if u.ID >= offset {
				offset = u.ID + 1
			}
			select {
			case updates <- u:
			case <-stop:
				return
			}
		}
	}
}
