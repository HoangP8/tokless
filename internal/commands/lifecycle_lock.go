package commands

import headroompkg "github.com/HoangP8/tokless/internal/headroom"

// acquireConfigLock serializes init/update/disable against each other:
// all three mutate the same agent config files, and init/disable carry
// rollback logic that assumes a single writer. Test seam.
var acquireConfigLock = headroompkg.AcquireConfigLifecycleLock
