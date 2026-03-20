package notifier

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"keeper/internal/config"

	"github.com/wneessen/go-mail"
)

type emailNotificationGateway struct {
	smtpServer string
	smtpPort   int
	username   string
	password   string
	recepients []string
}

func startEmailNotificationService(
	ctx context.Context,
	conf *config.Config,
	idx int,
) (chan<- notificationMessage, error) {
	if conf.EmailNotifications[idx].SMTPServer == "" ||
		conf.EmailNotifications[idx].SMPTPort == 0 ||
		conf.EmailNotifications[idx].Username == "" ||
		conf.EmailNotifications[idx].Password == "" ||
		len(conf.EmailNotifications[idx].Recepients) == 0 {
		return nil, fmt.Errorf("incomplete SMTP configuration")
	}

	gateway := &emailNotificationGateway{
		smtpServer: conf.EmailNotifications[idx].SMTPServer,
		smtpPort:   conf.EmailNotifications[idx].SMPTPort,
		username:   conf.EmailNotifications[idx].Username,
		password:   conf.EmailNotifications[idx].Password,
		recepients: conf.EmailNotifications[idx].Recepients,
	}

	return gateway.startSender(ctx), nil
}

func (e *emailNotificationGateway) startSender(ctx context.Context) chan<- notificationMessage {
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

				if err := e.sendEmail(ctx, msg.title, msg.message); err != nil {
					slog.Error("Failed to send email notification", "error", err)
				}
				lastSentAt = time.Now()
			}
		}
	}()

	return messages
}

func (e *emailNotificationGateway) sendEmail(ctx context.Context, title, message string) error {
	m := mail.NewMsg()
	_ = m.From("do-not-reply@keeper.com")
	// _ = m.From("alerts.sia@utcluj.ro")
	_ = m.To(e.recepients...)
	m.Subject(title)
	m.SetBodyString(mail.TypeTextPlain, message)
	// m.SetBodyString(mail.TypeTextHTML, "<h1>Hello</h1>") // Easy HTML support

	c, err := mail.NewClient(e.smtpServer, mail.WithPort(e.smtpPort),
		mail.WithSMTPAuth(mail.SMTPAuthPlain), mail.WithUsername(e.username),
		mail.WithSSL(),
		mail.WithPassword(e.password))
	if err != nil {
		return fmt.Errorf("failed to create mail client: %w", err)
	}

	if err := c.DialAndSendWithContext(ctx, m); err != nil {
		return fmt.Errorf("failed to send email: %w", err)
	}

	return nil
}
