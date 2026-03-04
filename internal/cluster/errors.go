package cluster

import "errors"

var ErrThisNodeNotFound = errors.New("self node not found in cluster")
