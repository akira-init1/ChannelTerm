//go:build !linux

package command

import (
	"context"
	"errors"
	"net"
)

func checkReviewDirectory(string) error {
	return errors.New("the isolated-account operator review listener currently requires Linux")
}

func dialReviewSocket(context.Context, string) (net.Conn, error) {
	return nil, errors.New("the isolated-account operator review listener currently requires Linux")
}
