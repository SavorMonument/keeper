// Package notifier provides a service for sending notifications to the admin
package notifier

type Priority int

const (
	Low Priority = iota
	Medium
	High
)

type Notifier interface {
	SendNotification(message string, priority Priority) error
}

type EmailNotifier struct{}

type TelegramNotifier struct{}
