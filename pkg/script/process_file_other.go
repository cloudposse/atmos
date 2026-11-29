//go:build !unix

package script

// noFollowFlag is zero where the platform has no O_NOFOLLOW; the Lstat check still refuses links.
const noFollowFlag = 0
