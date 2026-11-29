//go:build !unix

package script

// noFollowFlag is zero where the platform has no O_NOFOLLOW; the Lstat checks still refuse links.
const noFollowFlag = 0

// nonBlockFlag is zero where the platform has no O_NONBLOCK for files.
const nonBlockFlag = 0
