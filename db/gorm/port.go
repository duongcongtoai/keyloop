package gorm

import (
	"hash/fnv"
)

// ProjectToTestPort takes a name of a project and maps it to a port within a specified range.
// This should be used to automatically use unique names for Postgres ports.
func ProjectToTestPort(projectName string) int {
	const (
		minPort = 10000 // Starting range to avoid common system ports
		maxPort = 60000 // Ending range
	)

	// Create a new 32-bit FNV-1a hash
	h := fnv.New32a()
	h.Write([]byte(projectName))

	// Convert the hash to a uint32, then use modulo to fit the range
	hashValue := h.Sum32()

	// Ensure the port falls between minPort and maxPort
	port := int(hashValue%(maxPort-minPort+1)) + minPort

	return port
}
