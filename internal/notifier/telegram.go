package notifier

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"keeper/internal/config"

	"github.com/go-telegram/bot"
)

type telegramNotificationGateway struct {
	botToken string
	chatID   string
	b        *bot.Bot
}

func newTelegramnoficationGatewayFromConfig(conf *config.Config, idx int) (*telegramNotificationGateway, error) {
	if conf.TelegramNotifications[idx].Token == "" || conf.TelegramNotifications[idx].ChatID == "" {
		return nil, fmt.Errorf("incomplete Telegram configuration")
	}

	token := conf.TelegramNotifications[idx].Token
	b, err := bot.New(token)
	if err != nil {
		panic(err)
	}

	return &telegramNotificationGateway{
		botToken: token,
		chatID:   conf.TelegramNotifications[idx].ChatID,
		b:        b,
	}, nil
}

func (t *telegramNotificationGateway) startSender(ctx context.Context) chan<- notificationMessage {
	messages := make(chan notificationMessage, 10)

	go func() {
		var lastSentAt time.Time

		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-messages:
				if !lastSentAt.IsZero() {
					if wait := time.Until(lastSentAt.Add(time.Second)); wait > 0 {
						time.Sleep(wait)
					}
				}

				if err := t.sendTelegram(ctx, msg.title, msg.message); err != nil {
					slog.Error("Failed to send telegram notification", "error", err)
				}
				lastSentAt = time.Now()
			}
		}
	}()

	return messages
}

func (t *telegramNotificationGateway) sendTelegram(ctx context.Context, title, message string) error {
	_, err := t.b.SendMessage(ctx, &bot.SendMessageParams{
		ChatID: t.chatID,
		Text:   fmt.Sprintf("%s\n\n%s", title, message),
	})
	return err
}
