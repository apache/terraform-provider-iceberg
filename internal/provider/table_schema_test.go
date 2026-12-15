// Licensed to the Apache Software Foundation (ASF) under one or more
// contributor license agreements.  See the NOTICE file distributed with
// this work for additional information regarding copyright ownership.
// The ASF licenses this file to You under the Apache License, Version 2.0
// (the "License"); you may not use this file except in compliance with
// the License.  You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package provider

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/apache/iceberg-go"
	"github.com/apache/iceberg-go/table"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// schemaOf builds a single-field schema for "data" with id 2, alongside a
// fixed required "id" field so the fixtures resemble a real table.
func schemaOf(dataType iceberg.Type, dataRequired bool) *iceberg.Schema {
	return iceberg.NewSchema(0,
		iceberg.NestedField{ID: 1, Name: "id", Type: iceberg.PrimitiveTypes.Int64, Required: true},
		iceberg.NestedField{ID: 2, Name: "data", Type: dataType, Required: dataRequired},
	)
}

func listOf(element iceberg.Type) iceberg.Type {
	return &iceberg.ListType{ElementID: 3, Element: element, ElementRequired: false}
}

func structOf(fieldType iceberg.Type) iceberg.Type {
	return &iceberg.StructType{FieldList: []iceberg.NestedField{
		{ID: 3, Name: "nested", Type: fieldType, Required: false},
	}}
}

func TestValidateSchemaEvolution(t *testing.T) {
	tests := []struct {
		name    string
		current *iceberg.Schema
		planned *iceberg.Schema
		wantErr string
	}{
		{
			name:    "unchanged",
			current: schemaOf(iceberg.PrimitiveTypes.String, false),
			planned: schemaOf(iceberg.PrimitiveTypes.String, false),
		},
		{
			name:    "rename",
			current: iceberg.NewSchema(0, iceberg.NestedField{ID: 1, Name: "old", Type: iceberg.PrimitiveTypes.String}),
			planned: iceberg.NewSchema(0, iceberg.NestedField{ID: 1, Name: "new", Type: iceberg.PrimitiveTypes.String}),
		},
		{
			name:    "add field",
			current: iceberg.NewSchema(0, iceberg.NestedField{ID: 1, Name: "id", Type: iceberg.PrimitiveTypes.Int64, Required: true}),
			planned: schemaOf(iceberg.PrimitiveTypes.String, false),
		},
		{
			name:    "drop field",
			current: schemaOf(iceberg.PrimitiveTypes.String, false),
			planned: iceberg.NewSchema(0, iceberg.NestedField{ID: 1, Name: "id", Type: iceberg.PrimitiveTypes.Int64, Required: true}),
		},
		{
			name:    "int to long",
			current: schemaOf(iceberg.PrimitiveTypes.Int32, false),
			planned: schemaOf(iceberg.PrimitiveTypes.Int64, false),
		},
		{
			name:    "float to double",
			current: schemaOf(iceberg.PrimitiveTypes.Float32, false),
			planned: schemaOf(iceberg.PrimitiveTypes.Float64, false),
		},
		{
			name:    "decimal widened precision",
			current: schemaOf(iceberg.DecimalTypeOf(9, 2), false),
			planned: schemaOf(iceberg.DecimalTypeOf(18, 2), false),
		},
		{
			name:    "required to optional",
			current: schemaOf(iceberg.PrimitiveTypes.String, true),
			planned: schemaOf(iceberg.PrimitiveTypes.String, false),
		},
		{
			name:    "list element promoted",
			current: schemaOf(listOf(iceberg.PrimitiveTypes.Int32), false),
			planned: schemaOf(listOf(iceberg.PrimitiveTypes.Int64), false),
		},
		{
			name:    "long to string",
			current: schemaOf(iceberg.PrimitiveTypes.Int64, false),
			planned: schemaOf(iceberg.PrimitiveTypes.String, false),
			wantErr: `field "data" (id 2): string is not a valid type promotion from long`,
		},
		{
			name:    "string to long",
			current: schemaOf(iceberg.PrimitiveTypes.String, false),
			planned: schemaOf(iceberg.PrimitiveTypes.Int64, false),
			wantErr: `field "data" (id 2): long is not a valid type promotion from string`,
		},
		{
			name:    "long to int",
			current: schemaOf(iceberg.PrimitiveTypes.Int64, false),
			planned: schemaOf(iceberg.PrimitiveTypes.Int32, false),
			wantErr: `field "data" (id 2): int is not a valid type promotion from long`,
		},
		{
			name:    "double to float",
			current: schemaOf(iceberg.PrimitiveTypes.Float64, false),
			planned: schemaOf(iceberg.PrimitiveTypes.Float32, false),
			wantErr: `field "data" (id 2): float is not a valid type promotion from double`,
		},
		{
			name:    "decimal reduced precision",
			current: schemaOf(iceberg.DecimalTypeOf(18, 2), false),
			planned: schemaOf(iceberg.DecimalTypeOf(9, 2), false),
			wantErr: `field "data" (id 2): decimal(9, 2) is not a valid type promotion from decimal(18, 2)`,
		},
		{
			name:    "optional to required",
			current: schemaOf(iceberg.PrimitiveTypes.String, false),
			planned: schemaOf(iceberg.PrimitiveTypes.String, true),
			wantErr: `field "data" (id 2): changing a field from optional to required is not an allowed schema evolution`,
		},
		{
			name:    "primitive to struct",
			current: schemaOf(iceberg.PrimitiveTypes.String, false),
			planned: schemaOf(structOf(iceberg.PrimitiveTypes.String), false),
			wantErr: `field "data" (id 2): cannot change field type from string to struct<`,
		},
		{
			name:    "struct to primitive",
			current: schemaOf(structOf(iceberg.PrimitiveTypes.String), false),
			planned: schemaOf(iceberg.PrimitiveTypes.String, false),
			wantErr: `field "data" (id 2): cannot change field type from struct<`,
		},
		{
			name:    "list to struct",
			current: schemaOf(listOf(iceberg.PrimitiveTypes.String), false),
			planned: schemaOf(structOf(iceberg.PrimitiveTypes.String), false),
			wantErr: `field "data" (id 2): cannot change field type from list<string> to struct<`,
		},
		{
			name:    "list element demoted",
			current: schemaOf(listOf(iceberg.PrimitiveTypes.Int64), false),
			planned: schemaOf(listOf(iceberg.PrimitiveTypes.String), false),
			wantErr: `field "element" (id 3): string is not a valid type promotion from long`,
		},
		{
			name:    "struct field demoted",
			current: schemaOf(structOf(iceberg.PrimitiveTypes.Int64), false),
			planned: schemaOf(structOf(iceberg.PrimitiveTypes.String), false),
			wantErr: `field "nested" (id 3): string is not a valid type promotion from long`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSchemaEvolution(tt.current, tt.planned)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}

				return
			}

			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestValidateFieldIDParents(t *testing.T) {
	child := iceberg.NestedField{ID: 3, Name: "child", Type: iceberg.PrimitiveTypes.Int64, Required: false}

	twoStructs := func(leftFields, rightFields []iceberg.NestedField) *iceberg.Schema {
		return iceberg.NewSchema(0,
			iceberg.NestedField{ID: 1, Name: "left", Type: &iceberg.StructType{FieldList: leftFields}, Required: false},
			iceberg.NestedField{ID: 2, Name: "right", Type: &iceberg.StructType{FieldList: rightFields}, Required: false},
		)
	}

	twoLists := func(leftElemID, rightElemID int) *iceberg.Schema {
		return iceberg.NewSchema(0,
			iceberg.NestedField{ID: 1, Name: "left", Type: &iceberg.ListType{
				ElementID: leftElemID, Element: iceberg.PrimitiveTypes.Int64, ElementRequired: false,
			}, Required: false},
			iceberg.NestedField{ID: 2, Name: "right", Type: &iceberg.ListType{
				ElementID: rightElemID, Element: iceberg.PrimitiveTypes.String, ElementRequired: false,
			}, Required: false},
		)
	}

	twoMaps := func(leftKeyID, leftValueID, rightKeyID, rightValueID int) *iceberg.Schema {
		return iceberg.NewSchema(0,
			iceberg.NestedField{ID: 1, Name: "left", Type: &iceberg.MapType{
				KeyID: leftKeyID, KeyType: iceberg.PrimitiveTypes.String,
				ValueID: leftValueID, ValueType: iceberg.PrimitiveTypes.Int64, ValueRequired: false,
			}, Required: false},
			iceberg.NestedField{ID: 2, Name: "right", Type: &iceberg.MapType{
				KeyID: rightKeyID, KeyType: iceberg.PrimitiveTypes.String,
				ValueID: rightValueID, ValueType: iceberg.PrimitiveTypes.Int32, ValueRequired: false,
			}, Required: false},
		)
	}

	// list<map<string, struct<item: long>>> under left and right branches.
	deepListMapStruct := func(leftItemID, rightItemID int) *iceberg.Schema {
		branch := func(listID, elemID, keyID, valueID, itemID int, name string) iceberg.NestedField {
			return iceberg.NestedField{ID: listID, Name: name, Type: &iceberg.ListType{
				ElementID: elemID,
				Element: &iceberg.MapType{
					KeyID: keyID, KeyType: iceberg.PrimitiveTypes.String,
					ValueID: valueID,
					ValueType: &iceberg.StructType{FieldList: []iceberg.NestedField{
						{ID: itemID, Name: "item", Type: iceberg.PrimitiveTypes.Int64, Required: false},
					}},
					ValueRequired: false,
				},
				ElementRequired: false,
			}, Required: false}
		}

		return iceberg.NewSchema(0,
			branch(1, 3, 4, 5, leftItemID, "left"),
			branch(2, 7, 8, 9, rightItemID, "right"),
		)
	}

	tests := []struct {
		name    string
		current *iceberg.Schema
		planned *iceberg.Schema
		wantErr string
	}{
		{
			name:    "struct child stays under same parent",
			current: twoStructs([]iceberg.NestedField{child}, nil),
			planned: twoStructs([]iceberg.NestedField{child}, nil),
		},
		{
			name:    "struct child renamed under same parent",
			current: twoStructs([]iceberg.NestedField{child}, nil),
			planned: twoStructs([]iceberg.NestedField{{ID: 3, Name: "renamed", Type: iceberg.PrimitiveTypes.Int64, Required: false}}, nil),
		},
		{
			name:    "struct child dropped and new id added under other parent",
			current: twoStructs([]iceberg.NestedField{child}, nil),
			planned: twoStructs(nil, []iceberg.NestedField{{ID: 4, Name: "child", Type: iceberg.PrimitiveTypes.Int64, Required: false}}),
		},
		{
			name:    "struct child moved between parents",
			current: twoStructs([]iceberg.NestedField{child}, nil),
			planned: twoStructs(nil, []iceberg.NestedField{child}),
			wantErr: `field "child" (id 3): cannot move from parent id 1 ("left") to parent id 2 ("right")`,
		},
		{
			name:    "list element moved between parents",
			current: twoLists(3, 4),
			planned: twoLists(5, 3),
			wantErr: `field "element" (id 3): cannot move from parent id 1 ("left") to parent id 2 ("right")`,
		},
		{
			name:    "map key moved between parents",
			current: twoMaps(3, 4, 5, 6),
			planned: twoMaps(7, 4, 3, 6),
			wantErr: `field "key" (id 3): cannot move from parent id 1 ("left") to parent id 2 ("right")`,
		},
		{
			name:    "map value moved between parents",
			current: twoMaps(3, 4, 5, 6),
			planned: twoMaps(3, 7, 5, 4),
			wantErr: `field "value" (id 4): cannot move from parent id 1 ("left") to parent id 2 ("right")`,
		},
		{
			name:    "map key and value stay under same map parent",
			current: twoMaps(3, 4, 5, 6),
			planned: twoMaps(3, 4, 5, 6),
		},
		{
			name: "nested fields reordered under same map-value struct parent",
			current: iceberg.NewSchema(0,
				iceberg.NestedField{ID: 1, Name: "m", Type: &iceberg.MapType{
					KeyID: 2, KeyType: iceberg.PrimitiveTypes.String,
					ValueID: 3, ValueType: &iceberg.StructType{FieldList: []iceberg.NestedField{
						{ID: 4, Name: "a", Type: iceberg.PrimitiveTypes.Int64, Required: false},
						{ID: 5, Name: "b", Type: iceberg.PrimitiveTypes.String, Required: false},
					}}, ValueRequired: false,
				}, Required: false},
			),
			planned: iceberg.NewSchema(0,
				iceberg.NestedField{ID: 1, Name: "m", Type: &iceberg.MapType{
					KeyID: 2, KeyType: iceberg.PrimitiveTypes.String,
					ValueID: 3, ValueType: &iceberg.StructType{FieldList: []iceberg.NestedField{
						{ID: 5, Name: "b", Type: iceberg.PrimitiveTypes.String, Required: false},
						{ID: 4, Name: "a", Type: iceberg.PrimitiveTypes.Int64, Required: false},
					}}, ValueRequired: false,
				}, Required: false},
			),
		},
		{
			name: "root field moved into a struct",
			current: iceberg.NewSchema(0,
				iceberg.NestedField{ID: 1, Name: "wrapper", Type: &iceberg.StructType{}, Required: false},
				iceberg.NestedField{ID: 3, Name: "data", Type: iceberg.PrimitiveTypes.String, Required: false},
			),
			planned: iceberg.NewSchema(0,
				iceberg.NestedField{ID: 1, Name: "wrapper", Type: &iceberg.StructType{FieldList: []iceberg.NestedField{
					{ID: 3, Name: "data", Type: iceberg.PrimitiveTypes.String, Required: false},
				}}, Required: false},
			),
			wantErr: `field "data" (id 3): cannot move from parent table root to parent id 1 ("wrapper")`,
		},
		{
			name: "nested field moved to table root",
			current: iceberg.NewSchema(0,
				iceberg.NestedField{ID: 1, Name: "wrapper", Type: &iceberg.StructType{FieldList: []iceberg.NestedField{
					{ID: 3, Name: "data", Type: iceberg.PrimitiveTypes.String, Required: false},
				}}, Required: false},
			),
			planned: iceberg.NewSchema(0,
				iceberg.NestedField{ID: 1, Name: "wrapper", Type: &iceberg.StructType{}, Required: false},
				iceberg.NestedField{ID: 3, Name: "data", Type: iceberg.PrimitiveTypes.String, Required: false},
			),
			wantErr: `field "data" (id 3): cannot move from parent id 1 ("wrapper") to parent table root`,
		},
		{
			name: "rename swap of parents that also moves children",
			// Swapping a/b by renaming and reparenting yields the same parent
			// name on both sides; the message must still show distinct ids.
			current: iceberg.NewSchema(0,
				iceberg.NestedField{ID: 1, Name: "a", Type: &iceberg.StructType{FieldList: []iceberg.NestedField{
					{ID: 3, Name: "x", Type: iceberg.PrimitiveTypes.Int64, Required: false},
				}}, Required: false},
				iceberg.NestedField{ID: 2, Name: "b", Type: &iceberg.StructType{FieldList: []iceberg.NestedField{
					{ID: 4, Name: "x", Type: iceberg.PrimitiveTypes.Int64, Required: false},
				}}, Required: false},
			),
			planned: iceberg.NewSchema(0,
				iceberg.NestedField{ID: 2, Name: "a", Type: &iceberg.StructType{FieldList: []iceberg.NestedField{
					{ID: 3, Name: "x", Type: iceberg.PrimitiveTypes.Int64, Required: false},
				}}, Required: false},
				iceberg.NestedField{ID: 1, Name: "b", Type: &iceberg.StructType{FieldList: []iceberg.NestedField{
					{ID: 4, Name: "x", Type: iceberg.PrimitiveTypes.Int64, Required: false},
				}}, Required: false},
			),
			wantErr: `field "x" (id 3): cannot move from parent id 1 ("a") to parent id 2 ("a")`,
		},
		{
			name:    "deep nested list-of-map-of-struct child stays",
			current: deepListMapStruct(6, 10),
			planned: deepListMapStruct(6, 10),
		},
		{
			name:    "deep nested list-of-map-of-struct child moved between branches",
			current: deepListMapStruct(6, 10),
			planned: deepListMapStruct(10, 6),
			wantErr: `field "item" (id 6): cannot move from parent id 5 ("value") to parent id 9 ("value")`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSchemaEvolution(tt.current, tt.planned)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}

				return
			}

			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

// TestValidateFieldIDParentsOmittedConfigIDs covers the update path where
// Terraform config leaves field ids unset and resolveFieldIDs restores them
// from prior state before parent validation runs.
func TestValidateFieldIDParentsOmittedConfigIDs(t *testing.T) {
	prior := icebergTableSchema{Fields: []icebergTableSchemaField{
		{
			ID: types.Int64Value(1), Name: "left", Type: "struct", Required: false,
			StructProperties: &icebergTableSchemaFieldStructProperties{Fields: []icebergTableSchemaField{
				{ID: types.Int64Value(3), Name: "child", Type: "long", Required: false},
			}},
		},
		{
			ID: types.Int64Value(2), Name: "right", Type: "struct", Required: false,
			StructProperties: &icebergTableSchemaFieldStructProperties{Fields: []icebergTableSchemaField{
				{ID: types.Int64Value(4), Name: "keep", Type: "string", Required: false},
			}},
		},
	}}

	planStable := icebergTableSchema{Fields: []icebergTableSchemaField{
		{
			ID: types.Int64Null(), Name: "left", Type: "struct", Required: false,
			StructProperties: &icebergTableSchemaFieldStructProperties{Fields: []icebergTableSchemaField{
				{ID: types.Int64Null(), Name: "child", Type: "long", Required: false},
			}},
		},
		{
			ID: types.Int64Null(), Name: "right", Type: "struct", Required: false,
			StructProperties: &icebergTableSchemaFieldStructProperties{Fields: []icebergTableSchemaField{
				{ID: types.Int64Null(), Name: "keep", Type: "string", Required: false},
			}},
		},
	}}
	planStable.resolveFieldIDs(&prior)
	planStable.assignFieldIDs(4)

	priorIceberg, err := prior.ToIceberg()
	if err != nil {
		t.Fatalf("prior ToIceberg: %v", err)
	}
	stableIceberg, err := planStable.ToIceberg()
	if err != nil {
		t.Fatalf("stable plan ToIceberg: %v", err)
	}
	if err := validateSchemaEvolution(priorIceberg, stableIceberg); err != nil {
		t.Fatalf("omitted ids on unchanged nested schema: %v", err)
	}
	if planStable.Fields[0].StructProperties.Fields[0].ID.ValueInt64() != 3 {
		t.Fatalf("expected child id resolved to 3, got %v", planStable.Fields[0].StructProperties.Fields[0].ID)
	}

	// Moving "child" under right without an explicit id assigns a fresh id
	// (path /right/child was not in prior), which is drop+add — allowed.
	planMoveByName := icebergTableSchema{Fields: []icebergTableSchemaField{
		{
			ID: types.Int64Null(), Name: "left", Type: "struct", Required: false,
			StructProperties: &icebergTableSchemaFieldStructProperties{Fields: nil},
		},
		{
			ID: types.Int64Null(), Name: "right", Type: "struct", Required: false,
			StructProperties: &icebergTableSchemaFieldStructProperties{Fields: []icebergTableSchemaField{
				{ID: types.Int64Null(), Name: "keep", Type: "string", Required: false},
				{ID: types.Int64Null(), Name: "child", Type: "long", Required: false},
			}},
		},
	}}
	planMoveByName.resolveFieldIDs(&prior)
	planMoveByName.assignFieldIDs(4)
	movedIceberg, err := planMoveByName.ToIceberg()
	if err != nil {
		t.Fatalf("moved plan ToIceberg: %v", err)
	}
	if err := validateSchemaEvolution(priorIceberg, movedIceberg); err != nil {
		t.Fatalf("omitted-id move-by-name should be drop+add, got %v", err)
	}
	childID := planMoveByName.Fields[1].StructProperties.Fields[1].ID.ValueInt64()
	if childID == 3 {
		t.Fatalf("expected fresh id for /right/child, still got prior id 3")
	}

	// Keeping the prior child id while placing it under right must still fail.
	planReparentExplicit := icebergTableSchema{Fields: []icebergTableSchemaField{
		{
			ID: types.Int64Null(), Name: "left", Type: "struct", Required: false,
			StructProperties: &icebergTableSchemaFieldStructProperties{Fields: nil},
		},
		{
			ID: types.Int64Null(), Name: "right", Type: "struct", Required: false,
			StructProperties: &icebergTableSchemaFieldStructProperties{Fields: []icebergTableSchemaField{
				{ID: types.Int64Null(), Name: "keep", Type: "string", Required: false},
				{ID: types.Int64Value(3), Name: "child", Type: "long", Required: false},
			}},
		},
	}}
	planReparentExplicit.resolveFieldIDs(&prior)
	planReparentExplicit.assignFieldIDs(4)
	reparentIceberg, err := planReparentExplicit.ToIceberg()
	if err != nil {
		t.Fatalf("reparent plan ToIceberg: %v", err)
	}
	err = validateSchemaEvolution(priorIceberg, reparentIceberg)
	if err == nil {
		t.Fatal("expected reparent with explicit id to fail")
	}
	want := `field "child" (id 3): cannot move from parent id 1 ("left") to parent id 2 ("right")`
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("expected error containing %q, got %v", want, err)
	}
}

func TestValidateFieldIDsReservedRange(t *testing.T) {
	schemaWithIDs := func(ids ...int64) icebergTableSchema {
		var s icebergTableSchema
		for i, id := range ids {
			s.Fields = append(s.Fields, icebergTableSchemaField{
				ID:   types.Int64Value(id),
				Name: fmt.Sprintf("f%d", i),
				Type: "long",
			})
		}

		return s
	}

	tests := []struct {
		name    string
		schema  icebergTableSchema
		wantErr string
	}{
		{name: "max usable id", schema: schemaWithIDs(1, 2147483447)},
		{name: "first reserved id", schema: schemaWithIDs(1, 2147483448), wantErr: "id 2147483448"},
		{name: "last reserved id", schema: schemaWithIDs(1, 2147483647), wantErr: "id 2147483647"},
		{name: "negative id", schema: schemaWithIDs(1, -1), wantErr: "id -1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.schema.validateFieldIDs()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}

				return
			}

			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestAssignFieldIDsIntoReservedRange(t *testing.T) {
	// The fresh id assigned after 2147483447 is reserved.
	s := icebergTableSchema{Fields: []icebergTableSchemaField{
		{ID: types.Int64Value(2147483447), Name: "a", Type: "long"},
		{ID: types.Int64Null(), Name: "b", Type: "long"},
	}}
	s.assignFieldIDs(0)
	if err := s.validateFieldIDs(); err == nil || !strings.Contains(err.Error(), "id 2147483448") {
		t.Fatalf("expected reserved id error, got %v", err)
	}
}

func TestPartitionSpecSourceIDsRoundTrip(t *testing.T) {
	tests := []struct {
		name      string
		specJSON  string
		sourceIDs []int64
	}{
		{
			name:      "single source",
			specJSON:  `{"spec-id": 1, "fields": [{"source-id": 1, "field-id": 1000, "name": "id_bucket", "transform": "bucket[16]"}]}`,
			sourceIDs: []int64{1},
		},
		{
			name:      "multi source",
			specJSON:  `{"spec-id": 1, "fields": [{"source-ids": [1, 2], "field-id": 1000, "name": "id_data_bucket", "transform": "bucket[16]"}]}`,
			sourceIDs: []int64{1, 2},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var want iceberg.PartitionSpec
			if err := json.Unmarshal([]byte(tt.specJSON), &want); err != nil {
				t.Fatalf("unmarshal spec: %v", err)
			}

			var s icebergTablePartitionSpec
			if err := s.FromIceberg(want, schemaOf(iceberg.PrimitiveTypes.String, false)); err != nil {
				t.Fatalf("FromIceberg: %v", err)
			}
			if got := int64sOf(t, s.Fields[0].SourceIDs); !slices.Equal(got, tt.sourceIDs) {
				t.Errorf("expected source ids %v, got %v", tt.sourceIDs, got)
			}

			got, err := s.ToIceberg(schemaOf(iceberg.PrimitiveTypes.String, false))
			if err != nil {
				t.Fatalf("ToIceberg: %v", err)
			}
			if !got.Equals(want) {
				t.Errorf("expected spec %v after round trip, got %v", want, *got)
			}
		})
	}
}

func TestValidateNewFieldIDs(t *testing.T) {
	// last-column-id 5 is above any id a schema used.
	metadata, err := table.ParseMetadataString(`{
		"format-version": 2,
		"table-uuid": "9c12d441-03fe-4693-9a96-a0705ddf69c1",
		"location": "s3://warehouse/table",
		"last-sequence-number": 0,
		"last-updated-ms": 1700000000000,
		"last-column-id": 5,
		"current-schema-id": 1,
		"schemas": [
			{"type": "struct", "schema-id": 0, "fields": [
				{"id": 1, "name": "id", "required": true, "type": "long"},
				{"id": 2, "name": "dropped", "required": false, "type": "string"},
				{"id": 3, "name": "tags", "required": false, "type": {
					"type": "list", "element-id": 4, "element": "string", "element-required": false}}
			]},
			{"type": "struct", "schema-id": 1, "fields": [
				{"id": 1, "name": "id", "required": true, "type": "long"}
			]}
		],
		"default-spec-id": 0,
		"partition-specs": [{"spec-id": 0, "fields": []}],
		"last-partition-id": 999,
		"default-sort-order-id": 0,
		"sort-orders": [{"order-id": 0, "fields": []}]
	}`)
	if err != nil {
		t.Fatalf("parse metadata: %v", err)
	}

	id := iceberg.NestedField{ID: 1, Name: "id", Type: iceberg.PrimitiveTypes.Int64, Required: true}
	withField := func(f iceberg.NestedField) *iceberg.Schema {
		return iceberg.NewSchema(2, id, f)
	}

	tests := []struct {
		name    string
		planned *iceberg.Schema
		wantErr string
	}{
		{name: "unchanged", planned: iceberg.NewSchema(2, id)},
		{
			name:    "new id above last-column-id",
			planned: withField(iceberg.NestedField{ID: 6, Name: "added", Type: iceberg.PrimitiveTypes.String}),
		},
		{
			name:    "dropped field id",
			planned: withField(iceberg.NestedField{ID: 2, Name: "replacement", Type: iceberg.PrimitiveTypes.String}),
			wantErr: `field "replacement" has id 2, which belonged to dropped field "dropped"`,
		},
		{
			name:    "dropped list element id",
			planned: withField(iceberg.NestedField{ID: 4, Name: "replacement", Type: iceberg.PrimitiveTypes.String}),
			wantErr: `which belonged to dropped field "tags.element"`,
		},
		{
			name:    "assigned id never in a schema",
			planned: withField(iceberg.NestedField{ID: 5, Name: "replacement", Type: iceberg.PrimitiveTypes.String}),
			wantErr: "new fields need ids above the last-column-id 5",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateNewFieldIDs(metadata, tt.planned)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}

				return
			}

			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func int64List(ids ...int64) types.List {
	elems := make([]attr.Value, len(ids))
	for i, id := range ids {
		elems[i] = types.Int64Value(id)
	}

	return types.ListValueMust(types.Int64Type, elems)
}

func stringList(names ...string) types.List {
	elems := make([]attr.Value, len(names))
	for i, name := range names {
		elems[i] = types.StringValue(name)
	}

	return types.ListValueMust(types.StringType, elems)
}

func int64sOf(t *testing.T, l types.List) []int64 {
	t.Helper()
	if l.IsNull() || l.IsUnknown() {
		t.Fatalf("expected a known list, got %v", l)
	}
	elems := l.Elements()
	out := make([]int64, len(elems))
	for i, e := range elems {
		out[i] = e.(types.Int64).ValueInt64()
	}

	return out
}

func stringsOf(t *testing.T, l types.List) []string {
	t.Helper()
	if l.IsNull() || l.IsUnknown() {
		t.Fatalf("expected a known list, got %v", l)
	}
	elems := l.Elements()
	out := make([]string, len(elems))
	for i, e := range elems {
		out[i] = e.(types.String).ValueString()
	}

	return out
}

// sourceRefSchema has a top-level column, a struct column, and a list of structs
// whose element field also answers to the short alias "points.x".
func sourceRefSchema() *iceberg.Schema {
	return iceberg.NewSchema(0,
		iceberg.NestedField{ID: 1, Name: "id", Type: iceberg.PrimitiveTypes.Int64, Required: true},
		iceberg.NestedField{ID: 2, Name: "event_time", Type: iceberg.PrimitiveTypes.TimestampTz},
		iceberg.NestedField{ID: 3, Name: "location", Type: &iceberg.StructType{FieldList: []iceberg.NestedField{
			{ID: 5, Name: "lat", Type: iceberg.PrimitiveTypes.Float64},
		}}},
		iceberg.NestedField{ID: 4, Name: "points", Type: &iceberg.ListType{
			ElementID: 6,
			Element: &iceberg.StructType{FieldList: []iceberg.NestedField{
				{ID: 7, Name: "x", Type: iceberg.PrimitiveTypes.Float64},
			}},
		}},
	)
}

func partitionFieldByName(names ...string) icebergTablePartitionField {
	return icebergTablePartitionField{
		SourceIDs:   types.ListNull(types.Int64Type),
		SourceNames: stringList(names...),
		FieldID:     types.Int64Unknown(),
		Name:        "p",
		Transform:   "identity",
	}
}

func sortFieldByName(name string) icebergTableSortField {
	return icebergTableSortField{
		SourceID:   types.Int64Null(),
		SourceName: types.StringValue(name),
		Transform:  "identity",
		Direction:  "asc",
		NullOrder:  "nulls-first",
	}
}

func TestPartitionSpecResolveSourceIDs(t *testing.T) {
	unknownIDs := partitionFieldByName("id")
	unknownIDs.SourceIDs = types.ListUnknown(types.Int64Type)

	idsSet := partitionFieldByName("id")
	idsSet.SourceIDs = int64List(9)

	idsSetNamesUnknown := partitionFieldByName()
	idsSetNamesUnknown.SourceIDs = int64List(1)
	idsSetNamesUnknown.SourceNames = types.ListUnknown(types.StringType)

	tests := []struct {
		name    string
		field   icebergTablePartitionField
		want    []int64
		wantErr string
	}{
		{name: "top-level column", field: partitionFieldByName("event_time"), want: []int64{2}},
		{name: "nested struct field", field: partitionFieldByName("location.lat"), want: []int64{5}},
		{name: "list element struct field", field: partitionFieldByName("points.element.x"), want: []int64{7}},
		{name: "multiple sources keep order", field: partitionFieldByName("event_time", "id"), want: []int64{2, 1}},
		{name: "unknown ids", field: unknownIDs, want: []int64{1}},
		{name: "ids already set", field: idsSet, want: []int64{9}},
		{name: "ids set and names unknown", field: idsSetNamesUnknown, want: []int64{1}},
		{name: "unknown column", field: partitionFieldByName("missing"), wantErr: `partition field "p": source column "missing" not found`},
		{name: "case mismatch", field: partitionFieldByName("Event_Time"), wantErr: `source column "Event_Time" not found`},
		{name: "short alias", field: partitionFieldByName("points.x"), wantErr: `source column "points.x" must be referenced by its full name "points.element.x"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := icebergTablePartitionSpec{Fields: []icebergTablePartitionField{tt.field}}
			err := spec.resolveSourceIDs(sourceRefSchema())

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
				}

				return
			}
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if got := int64sOf(t, spec.Fields[0].SourceIDs); !slices.Equal(got, tt.want) {
				t.Errorf("expected source ids %v, got %v", tt.want, got)
			}
		})
	}
}

func TestSortOrderResolveSourceIDs(t *testing.T) {
	unknownID := sortFieldByName("id")
	unknownID.SourceID = types.Int64Unknown()

	idSet := sortFieldByName("id")
	idSet.SourceID = types.Int64Value(9)

	idSetNameUnknown := sortFieldByName("")
	idSetNameUnknown.SourceID = types.Int64Value(1)
	idSetNameUnknown.SourceName = types.StringUnknown()

	tests := []struct {
		name    string
		field   icebergTableSortField
		want    int64
		wantErr string
	}{
		{name: "top-level column", field: sortFieldByName("event_time"), want: 2},
		{name: "nested struct field", field: sortFieldByName("location.lat"), want: 5},
		{name: "list element struct field", field: sortFieldByName("points.element.x"), want: 7},
		{name: "unknown id", field: unknownID, want: 1},
		{name: "id already set", field: idSet, want: 9},
		{name: "id set and name unknown", field: idSetNameUnknown, want: 1},
		{name: "unknown column", field: sortFieldByName("missing"), wantErr: `sort_order.fields[0]: source column "missing" not found`},
		{name: "case mismatch", field: sortFieldByName("ID"), wantErr: `source column "ID" not found`},
		{name: "short alias", field: sortFieldByName("points.x"), wantErr: `source column "points.x" must be referenced by its full name "points.element.x"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			order := icebergTableSortOrder{Fields: []icebergTableSortField{tt.field}}
			err := order.resolveSourceIDs(sourceRefSchema())

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
				}

				return
			}
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if got := order.Fields[0].SourceID.ValueInt64(); got != tt.want {
				t.Errorf("expected source id %d, got %d", tt.want, got)
			}
		})
	}
}

func TestPartitionSpecFromIcebergSourceNames(t *testing.T) {
	var spec iceberg.PartitionSpec
	specJSON := `{"spec-id": 1, "fields": [
		{"source-id": 2, "field-id": 1000, "name": "event_time_day", "transform": "day"},
		{"source-id": 5, "field-id": 1001, "name": "lat", "transform": "identity"},
		{"source-ids": [1, 2], "field-id": 1002, "name": "multi", "transform": "bucket[16]"},
		{"source-ids": [1, 99], "field-id": 1003, "name": "dropped", "transform": "bucket[16]"}
	]}`
	if err := json.Unmarshal([]byte(specJSON), &spec); err != nil {
		t.Fatalf("unmarshal spec: %v", err)
	}

	var s icebergTablePartitionSpec
	if err := s.FromIceberg(spec, sourceRefSchema()); err != nil {
		t.Fatalf("FromIceberg: %v", err)
	}

	want := [][]string{{"event_time"}, {"location.lat"}, {"id", "event_time"}, nil}
	for i, names := range want {
		got := s.Fields[i].SourceNames
		if names == nil {
			// One unresolvable id nulls the whole list.
			if !got.IsNull() {
				t.Errorf("field %d: expected null source names, got %v", i, got)
			}

			continue
		}
		if g := stringsOf(t, got); !slices.Equal(g, names) {
			t.Errorf("field %d: expected source names %v, got %v", i, names, g)
		}
	}
	if got := int64sOf(t, s.Fields[3].SourceIDs); !slices.Equal(got, []int64{1, 99}) {
		t.Errorf("expected source ids [1 99] for unresolvable field, got %v", got)
	}
}

func TestSortOrderFromIcebergSourceName(t *testing.T) {
	var order table.SortOrder
	orderJSON := `{"order-id": 1, "fields": [
		{"source-id": 2, "transform": "identity", "direction": "asc", "null-order": "nulls-first"},
		{"source-id": 5, "transform": "identity", "direction": "desc", "null-order": "nulls-last"},
		{"source-id": 99, "transform": "identity", "direction": "asc", "null-order": "nulls-first"}
	]}`
	if err := json.Unmarshal([]byte(orderJSON), &order); err != nil {
		t.Fatalf("unmarshal sort order: %v", err)
	}

	var s icebergTableSortOrder
	if err := s.FromIceberg(order, sourceRefSchema()); err != nil {
		t.Fatalf("FromIceberg: %v", err)
	}

	wantIDs := []int64{2, 5, 99}
	wantNames := []types.String{types.StringValue("event_time"), types.StringValue("location.lat"), types.StringNull()}
	for i := range wantIDs {
		if got := s.Fields[i].SourceID; !got.Equal(types.Int64Value(wantIDs[i])) {
			t.Errorf("field %d: expected source id %d, got %v", i, wantIDs[i], got)
		}
		if got := s.Fields[i].SourceName; !got.Equal(wantNames[i]) {
			t.Errorf("field %d: expected source name %v, got %v", i, wantNames[i], got)
		}
	}
}

func TestPartitionSpecJSONOmitsSourceNames(t *testing.T) {
	spec := icebergTablePartitionSpec{
		SpecID: types.Int64Null(),
		Fields: []icebergTablePartitionField{{
			SourceIDs:   int64List(2),
			SourceNames: stringList("event_time"),
			FieldID:     types.Int64Unknown(),
			Name:        "ts_day",
			Transform:   "day",
		}},
	}

	b, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if s := string(b); strings.Contains(s, "event_time") || strings.Contains(s, "source-name") || !strings.Contains(s, `"source-ids":[2]`) {
		t.Errorf("expected Iceberg JSON with source-ids and no source names, got %s", s)
	}

	got, err := spec.ToIceberg(sourceRefSchema())
	if err != nil {
		t.Fatalf("ToIceberg: %v", err)
	}
	if ids := got.Field(0).SourceIDs; !slices.Equal(ids, []int{2}) {
		t.Errorf("expected source ids [2], got %v", ids)
	}
}

func TestSortOrderJSONOmitsSourceName(t *testing.T) {
	order := icebergTableSortOrder{
		OrderID: types.Int64Null(),
		Fields: []icebergTableSortField{{
			SourceID:   types.Int64Value(2),
			SourceName: types.StringValue("event_time"),
			Transform:  "identity",
			Direction:  "desc",
			NullOrder:  "nulls-last",
		}},
	}

	b, err := json.Marshal(order)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if s := string(b); strings.Contains(s, "event_time") || strings.Contains(s, "source-name") || !strings.Contains(s, `"source-id":2`) {
		t.Errorf("expected Iceberg JSON with source-id and no source name, got %s", s)
	}

	got, err := order.ToIceberg(sourceRefSchema())
	if err != nil {
		t.Fatalf("ToIceberg: %v", err)
	}
	if f := got.Field(0); f.SourceID() != 2 || f.Direction != table.SortDESC || f.NullOrder != table.NullsLast {
		t.Errorf("unexpected sort field after conversion: %+v", f)
	}

	var back icebergTableSortOrder
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if f := back.Fields[0]; !f.SourceID.Equal(types.Int64Value(2)) || !f.SourceName.IsNull() {
		t.Errorf("expected source id 2 and null source name after round trip, got %+v", f)
	}
}

func TestToIcebergResolvesSourceNames(t *testing.T) {
	spec := icebergTablePartitionSpec{Fields: []icebergTablePartitionField{partitionFieldByName("event_time")}}
	gotSpec, err := spec.ToIceberg(sourceRefSchema())
	if err != nil {
		t.Fatalf("partition ToIceberg: %v", err)
	}
	if ids := gotSpec.Field(0).SourceIDs; !slices.Equal(ids, []int{2}) {
		t.Errorf("expected partition source ids [2], got %v", ids)
	}
	if !spec.Fields[0].SourceIDs.IsNull() {
		t.Errorf("expected ToIceberg to leave the partition spec unchanged, got source_ids %v", spec.Fields[0].SourceIDs)
	}

	order := icebergTableSortOrder{Fields: []icebergTableSortField{sortFieldByName("event_time")}}
	gotOrder, err := order.ToIceberg(sourceRefSchema())
	if err != nil {
		t.Fatalf("sort ToIceberg: %v", err)
	}
	if id := gotOrder.Field(0).SourceID(); id != 2 {
		t.Errorf("expected sort source id 2, got %d", id)
	}
	if !order.Fields[0].SourceID.IsNull() {
		t.Errorf("expected ToIceberg to leave the sort order unchanged, got source_id %v", order.Fields[0].SourceID)
	}
}

func TestToIcebergRejectsMissingSources(t *testing.T) {
	noSource := partitionFieldByName()
	noSource.SourceNames = types.ListNull(types.StringType)
	spec := icebergTablePartitionSpec{Fields: []icebergTablePartitionField{noSource}}
	if _, err := spec.ToIceberg(sourceRefSchema()); err == nil || !strings.Contains(err.Error(), `partition field "p" has neither source_ids nor source_names`) {
		t.Errorf("expected missing partition source error, got %v", err)
	}

	noSortSource := sortFieldByName("")
	noSortSource.SourceName = types.StringNull()
	order := icebergTableSortOrder{Fields: []icebergTableSortField{noSortSource}}
	if _, err := order.ToIceberg(sourceRefSchema()); err == nil || !strings.Contains(err.Error(), "sort_order.fields[0] has neither source_id nor source_name") {
		t.Errorf("expected missing sort source error, got %v", err)
	}
}
