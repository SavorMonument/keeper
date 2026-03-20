// Package notifier provides a service for sending notifications to the admin
package notifier

import (
	"context"
	"log/slog"

	"keeper/internal/config"
)

type NotifierService struct {
	gateways [][]chan<- notificationMessage
}

type notificationMessage struct {
	title   string
	message string
}

func NewNotifierServiceFromConfig(ctx context.Context, conf *config.Config) (*NotifierService, error) {
	gateways := make([][]chan<- notificationMessage, 3) // the 3 severity levels

	for idx, emailConf := range conf.EmailNotifications {
		severity, err := SeverityFromString(emailConf.Severity)
		if err != nil {
			slog.Warn("invalid email notification severity, defaulting to Low", "error", err)
			severity = Low
		}

		emailChan, err := startEmailNotificationService(ctx, conf, idx)
		if err != nil {
			slog.Warn("failed to create email gateway, skipping", "error", err)
			continue
		}

		gateways[severity] = append(gateways[severity], emailChan)
	}

	for idx, telegramConf := range conf.TelegramNotifications {
		severity, err := SeverityFromString(telegramConf.Severity)
		if err != nil {
			slog.Warn("invalid telegram notification severity, defaulting to Low", "error", err)
			severity = Low
		}

		telegramGateway, err := newTelegramnoficationGatewayFromConfig(conf, idx)
		if err != nil {
			slog.Warn("failed to create telegram gateway, skipping", "error", err)
			continue
		}

		gateways[severity] = append(gateways[severity], telegramGateway)
	}

	return &NotifierService{
		gateways: gateways,
	}, nil
}

func (n *NotifierService) SendNotification(ctx context.Context, severity Severity, title, message string) {
	_ = ctx

	for _, gateways := range n.gateways[:severity+1] {
		for _, gateway := range gateways {
			gateway <- notificationMessage{
				title:   title,
				message: message,
			}
		}
	}
}
