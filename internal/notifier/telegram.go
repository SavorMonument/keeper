package notifier

import (
	"context"
	"fmt"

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

func (t *telegramNotificationGateway) SendNotification(title, message string) error {
	_, err := t.b.SendMessage(context.Background(), &bot.SendMessageParams{
		ChatID: t.chatID,
		Text:   fmt.Sprintf("%s\n\n%s", title, message),
	})
	return err
}
