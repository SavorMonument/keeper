// Package notifier provides a service for sending notifications to the admin
package notifier

import (
	"context"
	"fmt"
	"log/slog"

	"keeper/internal/config"
)

type NotificationGateway interface {
	startSender(ctx context.Context) chan<- notificationMessage
}

type NotifierService struct {
	gateways   [][]NotificationGateway
	chans      [][]chan<- notificationMessage
	thisNodeID int
}

type notificationMessage struct {
	title   string
	message string
}

func NewNotifierServiceFromConfig(conf *config.Config, thisNodeID int) (*NotifierService, error) {
	gateways := make([][]NotificationGateway, 3)

	for idx, emailConf := range conf.EmailNotifications {
		severity, err := SeverityFromString(emailConf.Severity)
		if err != nil {
			slog.Warn("invalid email notification severity, defaulting to Low", "error", err)
			severity = Low
		}

		emailChan, err := newEmailNotificationService(conf, idx)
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

		telegramChan, err := newTelegramnoficationGatewayFromConfig(conf, idx)
		if err != nil {
			slog.Warn("failed to create telegram gateway, skipping", "error", err)
			continue
		}

		gateways[severity] = append(gateways[severity], telegramChan)
	}

	return &NotifierService{
		gateways:   gateways,
		thisNodeID: thisNodeID,
	}, nil
}

func (n *NotifierService) Start(ctx context.Context) {
	n.chans = make([][]chan<- notificationMessage, len(n.gateways))

	for severity, gws := range n.gateways {
		for _, gw := range gws {
			n.chans[severity] = append(n.chans[severity], gw.startSender(ctx))
		}
	}
}

func (n *NotifierService) SendNotification(severity Severity, title, message string) {
	for _, cs := range n.chans[:severity+1] {
		for _, c := range cs {
			select {
			case c <- notificationMessage{
				title:   fmt.Sprintf("Node %d - Severity %s\n%s", n.thisNodeID, severity.String(), title),
				message: message,
			}:
			default:
			}
		}
	}
}
