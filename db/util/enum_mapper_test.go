package util

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testStatusGRPC mirrors a generated gRPC enum value: its underlying type is
// int32, which is what EnumMapper's TGRPC constraint requires.
type testStatusGRPC int32

// testStatusDB mirrors a database enum column: its underlying type is string,
// which is what EnumMapper's TDB constraint requires.
type testStatusDB string

const (
	// grpcUnspecified is the sentinel a generated enum reserves for value 0.
	grpcUnspecified testStatusGRPC = 0

	// grpcActive is a mapped gRPC value paired with dbActive.
	grpcActive testStatusGRPC = 1

	// grpcCancelled is a mapped gRPC value paired with dbCancelled.
	grpcCancelled testStatusGRPC = 2

	// grpcMissing has no DB counterpart on purpose.
	grpcMissing testStatusGRPC = 99

	// grpcReserved is mapped only to prove the unspecified sentinel wins.
	grpcReserved testStatusGRPC = 7

	// dbActive is the DB value paired with grpcActive.
	dbActive testStatusDB = "ACTIVE"

	// dbCancelled is the DB value paired with grpcCancelled.
	dbCancelled testStatusDB = "CANCELLED"

	// dbReserved is the DB value paired with grpcReserved.
	dbReserved testStatusDB = "RESERVED"

	// dbMissing is not registered with the mapper.
	dbMissing testStatusDB = "MISSING"
)

// newTestMapper returns a mapper with both known pairs registered and the
// unspecified sentinel set, the shape every caller builds at init time.
func newTestMapper() *EnumMapper[testStatusGRPC, testStatusDB] {
	return NewEnumMapper[testStatusGRPC, testStatusDB]().
		Add(grpcActive, dbActive).
		Add(grpcCancelled, dbCancelled).
		Unspecified(grpcUnspecified)
}

// newMapperWithoutSentinel returns a mapper with both known pairs and no
// unspecified value, the configuration that turns nil references into errors.
func newMapperWithoutSentinel() *EnumMapper[testStatusGRPC, testStatusDB] {
	return NewEnumMapper[testStatusGRPC, testStatusDB]().
		Add(grpcActive, dbActive).
		Add(grpcCancelled, dbCancelled)
}

// TestEnumMapperAdd covers the mapping Add installs, the receiver it returns for
// chaining, and the "last write wins" behaviour when the same gRPC value is
// added twice. Add does not report duplicates: the second call silently
// overwrites the forward mapping while the abandoned DB value stays resolvable
// through the reverse map, which this test pins so the quirk is visible.
func TestEnumMapperAdd(t *testing.T) {
	t.Run("resolves_both_directions", func(t *testing.T) {
		em := NewEnumMapper[testStatusGRPC, testStatusDB]()

		require.Same(t, em, em.Add(grpcActive, dbActive), "Add must return the receiver for chaining")
		require.Same(t, em, em.Unspecified(grpcUnspecified), "Unspecified must return the receiver for chaining")

		gotDB, err := em.GRPC2DB(grpcActive)
		require.NoError(t, err)
		assert.Equal(t, dbActive, gotDB, "GRPC2DB(%d)", grpcActive)

		gotGRPC, err := em.DB2GRPC(dbActive)
		require.NoError(t, err)
		assert.Equal(t, grpcActive, gotGRPC, "DB2GRPC(%q)", dbActive)
	})

	t.Run("add_twice_same_grpc_last_wins", func(t *testing.T) {
		em := NewEnumMapper[testStatusGRPC, testStatusDB]().
			Add(grpcActive, dbActive).
			Add(grpcActive, dbCancelled)

		gotDB, err := em.GRPC2DB(grpcActive)
		require.NoError(t, err)
		assert.Equal(t, dbCancelled, gotDB, "the second Add must win in the forward direction")

		// Both DB values now map back to the same gRPC value: the reverse map is
		// not pruned, so the abandoned pair keeps resolving.
		for _, dbValue := range []testStatusDB{dbActive, dbCancelled} {
			gotGRPC, err := em.DB2GRPC(dbValue)
			require.NoError(t, err, "DB2GRPC(%q)", dbValue)
			assert.Equal(t, grpcActive, gotGRPC, "DB2GRPC(%q)", dbValue)
		}
	})

	t.Run("add_twice_same_db_last_wins", func(t *testing.T) {
		em := NewEnumMapper[testStatusGRPC, testStatusDB]().
			Add(grpcActive, dbActive).
			Add(grpcCancelled, dbActive)

		got, err := em.DB2GRPC(dbActive)
		require.NoError(t, err)
		assert.Equal(t, grpcCancelled, got, "the second Add must win in the reverse direction")

		// The forward map still holds the first pair, so grpcActive resolves.
		gotDB, err := em.GRPC2DB(grpcActive)
		require.NoError(t, err)
		assert.Equal(t, dbActive, gotDB, "GRPC2DB(%d)", grpcActive)
	})

	t.Run("unspecified_last_wins", func(t *testing.T) {
		em := newTestMapper().Unspecified(grpcMissing)

		got, err := em.DBRef2GRPC(nil)
		require.NoError(t, err)
		assert.Equal(t, grpcMissing, got, "the last Unspecified call must win")
	})
}

// TestEnumMapperGRPC2DB covers known and unknown gRPC values. The mapper builds
// its errors with fmt.Errorf and exports no error type, so errors.Is and
// errors.As cannot match them; each failure row therefore asserts the documented
// "invalid argument:" message together with the zero value of the result.
func TestEnumMapperGRPC2DB(t *testing.T) {
	tests := []struct {
		name    string
		grpc    testStatusGRPC
		want    testStatusDB
		wantErr string
	}{
		{name: "known_active", grpc: grpcActive, want: dbActive},
		{name: "known_cancelled", grpc: grpcCancelled, want: dbCancelled},
		{name: "unspecified_is_not_mapped", grpc: grpcUnspecified, wantErr: "invalid argument: unknown value 0"},
		{name: "unknown_value", grpc: grpcMissing, wantErr: "invalid argument: unknown value 99"},
		{name: "negative_value", grpc: testStatusGRPC(-1), wantErr: "invalid argument: unknown value -1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newTestMapper().GRPC2DB(tt.grpc)
			if tt.wantErr != "" {
				require.Error(t, err, "GRPC2DB(%d)", tt.grpc)
				assert.EqualError(t, err, tt.wantErr, "GRPC2DB(%d)", tt.grpc)
				assert.Equal(t, testStatusDB(""), got, "GRPC2DB(%d) must return the zero value with an error", tt.grpc)
				return
			}

			require.NoError(t, err, "GRPC2DB(%d)", tt.grpc)
			assert.Equal(t, tt.want, got, "GRPC2DB(%d)", tt.grpc)
		})
	}
}

// TestEnumMapperDB2GRPC covers known and unknown DB values, asserting the zero
// value and message alongside every error. See TestEnumMapperGRPC2DB for why the
// error is matched by message rather than with errors.Is.
func TestEnumMapperDB2GRPC(t *testing.T) {
	tests := []struct {
		name    string
		db      testStatusDB
		want    testStatusGRPC
		wantErr string
	}{
		{name: "known_active", db: dbActive, want: grpcActive},
		{name: "known_cancelled", db: dbCancelled, want: grpcCancelled},
		{name: "unknown_value", db: dbMissing, wantErr: "invalid argument: unknown value MISSING"},
		{name: "empty_string", db: "", wantErr: "invalid argument: unknown value "},
		{name: "wrong_case", db: "active", wantErr: "invalid argument: unknown value active"},
		{name: "sentinel_text", db: "UNSPECIFIED", wantErr: "invalid argument: unknown value UNSPECIFIED"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newTestMapper().DB2GRPC(tt.db)
			if tt.wantErr != "" {
				require.Error(t, err, "DB2GRPC(%q)", tt.db)
				assert.EqualError(t, err, tt.wantErr, "DB2GRPC(%q)", tt.db)
				assert.Equal(t, testStatusGRPC(0), got, "DB2GRPC(%q) must return the zero value with an error", tt.db)
				return
			}

			require.NoError(t, err, "DB2GRPC(%q)", tt.db)
			assert.Equal(t, tt.want, got, "DB2GRPC(%q)", tt.db)
		})
	}
}

// TestEnumMapperGRPC2DBRef covers the reference-returning direction: the
// unspecified sentinel maps to a nil reference, a known value maps to a pointer
// at it, and an unknown value yields a nil pointer plus an error. The sentinel
// check runs first, so a gRPC value that is both the sentinel and mapped still
// resolves to nil.
func TestEnumMapperGRPC2DBRef(t *testing.T) {
	tests := []struct {
		name    string
		mapper  func() *EnumMapper[testStatusGRPC, testStatusDB]
		grpc    testStatusGRPC
		want    *testStatusDB
		wantErr string
	}{
		{
			name:   "unspecified_is_nil",
			mapper: newTestMapper,
			grpc:   grpcUnspecified,
			want:   nil,
		},
		{
			name: "unspecified_wins_over_a_mapping",
			mapper: func() *EnumMapper[testStatusGRPC, testStatusDB] {
				return newTestMapper().Add(grpcReserved, dbReserved).Unspecified(grpcReserved)
			},
			grpc: grpcReserved,
			want: nil,
		},
		{
			name:   "known_active",
			mapper: newTestMapper,
			grpc:   grpcActive,
			want:   ptr(dbActive),
		},
		{
			name:   "known_cancelled",
			mapper: newTestMapper,
			grpc:   grpcCancelled,
			want:   ptr(dbCancelled),
		},
		{
			// Without a sentinel, the gRPC zero value is just another lookup miss:
			// it is not implicitly treated as unspecified.
			name:    "zero_value_without_sentinel",
			mapper:  newMapperWithoutSentinel,
			grpc:    grpcUnspecified,
			want:    nil,
			wantErr: "invalid argument: unknown value 0",
		},
		{
			name:    "unknown_value",
			mapper:  newTestMapper,
			grpc:    grpcMissing,
			want:    nil,
			wantErr: "invalid argument: unknown value 99",
		},
		{
			name:    "unknown_value_without_sentinel",
			mapper:  newMapperWithoutSentinel,
			grpc:    grpcMissing,
			want:    nil,
			wantErr: "invalid argument: unknown value 99",
		},
		{
			// The sentinel check runs before the mapping lookup, so a value that is
			// only the sentinel - with no DB pair - still resolves to a nil reference.
			name:   "sentinel_without_a_mapping",
			mapper: func() *EnumMapper[testStatusGRPC, testStatusDB] { return newTestMapper().Unspecified(grpcMissing) },
			grpc:   grpcMissing,
			want:   nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.mapper().GRPC2DBRef(tt.grpc)
			if tt.wantErr != "" {
				require.Error(t, err, "GRPC2DBRef(%d)", tt.grpc)
				assert.EqualError(t, err, tt.wantErr, "GRPC2DBRef(%d)", tt.grpc)
				assert.Nil(t, got, "GRPC2DBRef(%d) must return a nil pointer with an error", tt.grpc)
				return
			}

			require.NoError(t, err, "GRPC2DBRef(%d)", tt.grpc)
			if tt.want == nil {
				assert.Nil(t, got, "GRPC2DBRef(%d)", tt.grpc)
				return
			}

			require.NotNil(t, got, "GRPC2DBRef(%d)", tt.grpc)
			assert.Equal(t, *tt.want, *got, "GRPC2DBRef(%d)", tt.grpc)
		})
	}
}

// TestEnumMapperDBRef2GRPC covers the reference-accepting direction, including
// every nil-pointer case: a nil reference maps to the unspecified sentinel when
// one is configured and is an error when none is. A nil pointer is a valid
// argument here, never a panic. See TestEnumMapperGRPC2DB for why errors are
// matched by message.
func TestEnumMapperDBRef2GRPC(t *testing.T) {
	tests := []struct {
		name    string
		mapper  func() *EnumMapper[testStatusGRPC, testStatusDB]
		db      *testStatusDB
		want    testStatusGRPC
		wantErr string
	}{
		{
			name:   "nil_with_sentinel",
			mapper: newTestMapper,
			db:     nil,
			want:   grpcUnspecified,
		},
		{
			name:   "known_active",
			mapper: newTestMapper,
			db:     ptr(dbActive),
			want:   grpcActive,
		},
		{
			name:   "known_cancelled",
			mapper: newTestMapper,
			db:     ptr(dbCancelled),
			want:   grpcCancelled,
		},
		{
			name:    "nil_without_sentinel",
			mapper:  newMapperWithoutSentinel,
			db:      nil,
			wantErr: "invalid argument: no unspecified value set",
		},
		{
			name:    "nil_on_a_fresh_mapper",
			mapper:  func() *EnumMapper[testStatusGRPC, testStatusDB] { return NewEnumMapper[testStatusGRPC, testStatusDB]() },
			db:      nil,
			wantErr: "invalid argument: no unspecified value set",
		},
		{
			name:    "unknown_value",
			mapper:  newTestMapper,
			db:      ptr(dbMissing),
			wantErr: "invalid argument: unknown value MISSING",
		},
		{
			name:    "pointer_to_empty_string",
			mapper:  newTestMapper,
			db:      ptr(testStatusDB("")),
			wantErr: "invalid argument: unknown value ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			em := tt.mapper()
			got, err := em.DBRef2GRPC(tt.db)
			if tt.wantErr != "" {
				require.Error(t, err, "DBRef2GRPC(%s)", formatRef(tt.db))
				assert.EqualError(t, err, tt.wantErr, "DBRef2GRPC(%s)", formatRef(tt.db))
				assert.Zero(t, got, "DBRef2GRPC(%s) must return the zero value with an error", formatRef(tt.db))
				return
			}

			require.NoError(t, err, "DBRef2GRPC(%s)", formatRef(tt.db))
			assert.Equal(t, tt.want, got, "DBRef2GRPC(%s)", formatRef(tt.db))
		})
	}
}

// TestEnumMapperNilPointerSafety covers the two ways a pointer can be absent: a
// nil pointer argument, and a mapper whose internal maps were never initialised.
// Both must report an error instead of panicking. It also pins that
// GRPC2DBRef hands out a pointer to a copy, so a caller mutating the result
// cannot corrupt the mapper or the pointer handed to the next caller.
func TestEnumMapperNilPointerSafety(t *testing.T) {
	t.Run("zero_value_mapper_reports_errors", func(t *testing.T) {
		// NewEnumMapper is skipped on purpose: nil maps read as empty.
		var em EnumMapper[testStatusGRPC, testStatusDB]

		gotDB, err := em.GRPC2DB(grpcActive)
		require.Error(t, err, "GRPC2DB on an empty mapper")
		assert.Equal(t, testStatusDB(""), gotDB)

		gotGRPC, err := em.DB2GRPC(dbActive)
		require.Error(t, err, "DB2GRPC on an empty mapper")
		assert.Zero(t, gotGRPC)

		ref, err := em.GRPC2DBRef(grpcActive)
		require.Error(t, err, "GRPC2DBRef on an empty mapper")
		assert.Nil(t, ref)

		gotGRPC, err = em.DBRef2GRPC(nil)
		require.Error(t, err, "DBRef2GRPC(nil) on an empty mapper has no sentinel to return")
		assert.Zero(t, gotGRPC)
		assert.Equal(t, "invalid argument: no unspecified value set", err.Error())

		gotGRPC, err = em.DBRef2GRPC(ptr(dbActive))
		require.Error(t, err, "DBRef2GRPC on an empty mapper")
		assert.Zero(t, gotGRPC)
	})

	t.Run("returned_pointer_is_a_copy", func(t *testing.T) {
		em := newTestMapper()

		first, err := em.GRPC2DBRef(grpcActive)
		require.NoError(t, err)
		*first = "MUTATED"

		second, err := em.GRPC2DBRef(grpcActive)
		require.NoError(t, err)
		require.NotNil(t, second)
		assert.NotSame(t, first, second, "GRPC2DBRef must not hand out the same pointer twice")
		assert.Equal(t, dbActive, *second, "mutating a returned reference must not change the mapping")

		got, err := em.GRPC2DB(grpcActive)
		require.NoError(t, err)
		assert.Equal(t, dbActive, got, "mutating a returned reference must not change the mapping")
	})
}

// ptr returns a reference to v, for the DB-reference cases the mapper accepts.
func ptr(v testStatusDB) *testStatusDB {
	return &v
}

// formatRef renders a DB reference for test messages so a failure names the
// exact argument, including the nil case.
func formatRef(v *testStatusDB) string {
	if v == nil {
		return "nil"
	}
	return string(*v)
}
