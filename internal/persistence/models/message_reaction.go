package models

import "time"

// MessageReaction is one emoji a user put on a message in a session.
type MessageReaction struct {
	ID        uint   `gorm:"primaryKey"`
	UserID    string `gorm:"size:128;not null;uniqueIndex:idx_msgreact_user_session_msg_emoji,priority:1"`
	SessionID string `gorm:"size:128;not null;uniqueIndex:idx_msgreact_user_session_msg_emoji,priority:2"`
	MessageID string `gorm:"size:128;not null;uniqueIndex:idx_msgreact_user_session_msg_emoji,priority:3"`
	Emoji     string `gorm:"size:32;not null;uniqueIndex:idx_msgreact_user_session_msg_emoji,priority:4"`
	AppID     string `gorm:"size:128;not null;index"`
	CreatedAt time.Time
}
