package adapters

import (
	"fmt"
	"strconv"

	"github.com/boltdb/bolt"
)

var (
	telegramListsBucket           = []byte("telegram_lists")
	telegramKeyboardRemovedBucket = []byte("telegram_keyboard_removed")
)

// TelegramListsBoltDB maps a Telegram chat id to the id of that chat's list message.
type TelegramListsBoltDB struct{ db *bolt.DB }

func NewTelegramListsBoltDB(db *bolt.DB) (*TelegramListsBoltDB, error) {
	if err := db.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{telegramListsBucket, telegramKeyboardRemovedBucket} {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		return nil, fmt.Errorf("create bucket: %w", err)
	}

	return &TelegramListsBoltDB{db: db}, nil
}

func (s TelegramListsBoltDB) Get(chatID int64) (int, bool, error) {
	var raw []byte

	if err := s.db.View(func(tx *bolt.Tx) error {
		raw = tx.Bucket(telegramListsBucket).Get([]byte(strconv.FormatInt(chatID, 10)))

		if raw != nil {
			raw = append([]byte(nil), raw...) // value is only valid inside the tx
		}

		return nil
	}); err != nil {
		return 0, false, err
	}

	if raw == nil {
		return 0, false, nil
	}

	msgID, err := strconv.Atoi(string(raw))
	if err != nil {
		return 0, false, fmt.Errorf("parse message id %q: %w", raw, err)
	}

	return msgID, true, nil
}

func (s TelegramListsBoltDB) Set(chatID int64, msgID int) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(telegramListsBucket).Put([]byte(strconv.FormatInt(chatID, 10)), []byte(strconv.Itoa(msgID)))
	})
}

func (s TelegramListsBoltDB) All() (map[int64]int, error) {
	res := map[int64]int{}

	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(telegramListsBucket).ForEach(func(k, v []byte) error {
			chatID, err := strconv.ParseInt(string(k), 10, 64)
			if err != nil {
				return fmt.Errorf("parse chat id %q: %w", k, err)
			}

			msgID, err := strconv.Atoi(string(v))
			if err != nil {
				return fmt.Errorf("parse message id %q: %w", v, err)
			}

			res[chatID] = msgID

			return nil
		})
	})

	return res, err
}

// KeyboardRemoved tells whether the chat already got the message that removes the old reply keyboard.
func (s TelegramListsBoltDB) KeyboardRemoved(chatID int64) (bool, error) {
	var removed bool

	err := s.db.View(func(tx *bolt.Tx) error {
		removed = tx.Bucket(telegramKeyboardRemovedBucket).Get([]byte(strconv.FormatInt(chatID, 10))) != nil

		return nil
	})

	return removed, err
}

func (s TelegramListsBoltDB) SetKeyboardRemoved(chatID int64) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(telegramKeyboardRemovedBucket).Put([]byte(strconv.FormatInt(chatID, 10)), []byte("1"))
	})
}
