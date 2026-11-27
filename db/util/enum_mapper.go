package util

import "fmt"

// Helper for mapping GRPC enum types to DB enum types.
type EnumMapper[TGRPC ~int32, TDB ~string] struct {
	grpc2db     map[TGRPC]TDB
	db2grpc     map[TDB]TGRPC
	unspecified *TGRPC
}

// Construct a new enum mapper
func NewEnumMapper[TGRPC ~int32, TDB ~string]() *EnumMapper[TGRPC, TDB] {
	return &EnumMapper[TGRPC, TDB]{
		grpc2db: make(map[TGRPC]TDB),
		db2grpc: make(map[TDB]TGRPC),
	}
}

// Add a mapping value to the mapper.
// This should be used only during initialization.
func (em *EnumMapper[TGRPC, TDB]) Add(grpcValue TGRPC, dbValue TDB) *EnumMapper[TGRPC, TDB] {
	em.grpc2db[grpcValue] = dbValue
	em.db2grpc[dbValue] = grpcValue
	return em
}

// Sets the given GRPC "unspecified" value.
// This should be used only during initialization.
func (em *EnumMapper[TGRPC, TDB]) Unspecified(grpcValue TGRPC) *EnumMapper[TGRPC, TDB] {
	em.unspecified = &grpcValue
	return em
}

// Map a GRPC value into a DB value.
// Returns an InvalidArgument error if the GRPC value is not found.
func (em *EnumMapper[TGRPC, TDB]) GRPC2DB(grpcValue TGRPC) (TDB, error) {
	if result, ok := em.grpc2db[grpcValue]; ok {
		return result, nil
	}
	var zero TDB
	return zero, fmt.Errorf("invalid argument: unknown value %v", grpcValue)
}

// Map a DB value into a GRPC value.
// Returns an InvalidArgument error if the DB value is not found.
func (em *EnumMapper[TGRPC, TDB]) DB2GRPC(dbValue TDB) (TGRPC, error) {
	if result, ok := em.db2grpc[dbValue]; ok {
		return result, nil
	}
	var zero TGRPC
	return zero, fmt.Errorf("invalid argument: unknown value %s", dbValue)
}

// Map a GRPC value into a reference to a DB value.
// If the given GRPC value is the unspecified value, nil is returned.
// Returns an InvalidArgument error if the GRPC value is not found.
func (em *EnumMapper[TGRPC, TDB]) GRPC2DBRef(grpcValue TGRPC) (*TDB, error) {
	if em.unspecified != nil && *em.unspecified == grpcValue {
		return nil, nil
	}
	if result, ok := em.grpc2db[grpcValue]; ok {
		return &result, nil
	}
	return nil, fmt.Errorf("invalid argument: unknown value %v", grpcValue)
}

// Map a reference to a DB value into a GRPC value.
// If the given DB value is nil and an unspecified GRPC value is set, that unspecified value is returned.
// Returns an InvalidArgument error if the DB value is not found.
func (em *EnumMapper[TGRPC, TDB]) DBRef2GRPC(dbValue *TDB) (TGRPC, error) {
	var zero TGRPC
	if dbValue == nil {
		if em.unspecified != nil {
			return *em.unspecified, nil
		}
		return zero, fmt.Errorf("invalid argument: no unspecified value set")
	}
	if result, ok := em.db2grpc[*dbValue]; ok {
		return result, nil
	}
	return zero, fmt.Errorf("invalid argument: unknown value %s", *dbValue)
}
