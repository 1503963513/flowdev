// Package maintenance owns coordination keys shared by image cleanup, backups,
// and draft deletion. Database advisory locks make the coordination valid across
// the API process and the separate backup worker.
package maintenance

// LockKey serializes image-maintenance work and backups. Backup takes this
// session advisory lock exclusively for its database snapshot and image read.
// Cleanup only tries the lock and yields while a backup is active. The ASCII value
// is "FLOWMAIN".
const LockKey int64 = 0x464C4F574D41494E
