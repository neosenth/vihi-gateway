package streaming

import "strings"

var realtimeStreamPaths = map[string]struct{}{
	"/chat.v1.ChatService/MessageStream":                       {},
	"/user.v1.UserService/PresenceStream":                      {},
	"/notification.v1.NotificationService/StreamNotifications": {},
}

// IsRealtimeStreamPath reports whether the request path is one of the long-lived bidi stream RPCs.
func IsRealtimeStreamPath(path string) bool {
	_, ok := realtimeStreamPaths[strings.TrimSpace(path)]
	return ok
}
