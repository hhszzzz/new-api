// Copyright (C) 2023-2026 QuantumNous
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as
// published by the Free Software Foundation, either version 3 of the
// License, or (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.
//
// For commercial licensing, please contact support@quantumnous.com

package model

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func runModelLabStorageSuite(t *testing.T, db *gorm.DB, expectMySQLLongText bool) {
	t.Helper()
	ctx := context.Background()

	// Verify fresh and idempotent repeated AutoMigrate
	require.NoError(t, db.AutoMigrate(&ModelLabCase{}, &ModelLabRun{}, &ModelLabResult{}))
	require.NoError(t, db.AutoMigrate(&ModelLabCase{}, &ModelLabRun{}, &ModelLabResult{}))
	assert.True(t, db.Migrator().HasTable(&ModelLabCase{}))
	assert.True(t, db.Migrator().HasTable(&ModelLabRun{}))
	assert.True(t, db.Migrator().HasTable(&ModelLabResult{}))

	if expectMySQLLongText {
		colTypes, err := db.Migrator().ColumnTypes(&ModelLabResult{})
		require.NoError(t, err)
		found := map[string]string{}
		for _, ct := range colTypes {
			found[strings.ToLower(ct.Name())] = strings.ToLower(ct.DatabaseTypeName())
		}
		assert.Equal(t, "longtext", found["artifact_content"], "artifact_content should be longtext on MySQL")
		assert.Equal(t, "longtext", found["details_json"], "details_json should be longtext on MySQL")
	}

	// Case CRUD + lookup
	c := &ModelLabCase{
		CaseKey:         "test:pelican",
		Source:          ModelLabCaseSourceCustom,
		Category:        "svg",
		Title:           "Pelican SVG Test",
		Prompt:          ModelLabLongText("Draw a pelican riding a bicycle in SVG."),
		Renderer:        ModelLabRendererSVGSandbox,
		EvaluatorType:   ModelLabEvalSVGStructure,
		EvaluatorConfig: ModelLabLongText(`{"min_primitives":3}`),
		MaxTokens:       2048,
		Weight:          1.0,
		Enabled:         true,
		IncludeInBoard:  true,
		AllowSelfTest:   true,
		SortOrder:       10,
	}
	require.NoError(t, CreateModelLabCase(ctx, c))
	require.NotZero(t, c.ID)

	fetched, err := GetModelLabCaseByKey(ctx, "test:pelican")
	require.NoError(t, err)
	assert.Equal(t, "Pelican SVG Test", fetched.Title)

	// Run & Result CRUD + large payload (~100KB SVG)
	now := time.Now().Unix()
	run := &ModelLabRun{
		RunID:            "run-crossdb-1",
		Mode:             ModelLabModeBoard,
		Suite:            "degradation",
		TriggerType:      ModelLabTriggerManual,
		Status:           ModelLabRunSucceeded,
		TotalTargets:     1,
		CompletedTargets: 1,
		SummaryJSON:      ModelLabLongText(`{"total_probes":1,"passed":1}`),
		StartedAt:        now - 10,
		FinishedAt:       now,
	}
	require.NoError(t, CreateModelLabRun(ctx, run))

	largeSVG := "<svg>" + strings.Repeat("<circle cx=\"1\" cy=\"1\" r=\"1\"/>", 3000) + "</svg>"
	score := 92.5
	res := &ModelLabResult{
		RunID:           run.RunID,
		Mode:            ModelLabModeBoard,
		Suite:           "degradation",
		TargetPublicID:  "target-1",
		DisplayName:     "Demo Model",
		ModelName:       "gpt-4o",
		ProbeKey:        "test:pelican",
		Status:          ModelLabResultPassed,
		Score:           &score,
		Summary:         "passed",
		ArtifactType:    "svg",
		ArtifactContent: ModelLabLongText(largeSVG),
		DetailsJSON:     ModelLabLongText(`{"primitives":3000}`),
		LatencyMs:       123,
		CreatedAt:       now,
	}
	require.NoError(t, CreateModelLabResult(ctx, res))

	latestRun, err := GetLatestBoardRun(ctx, "degradation")
	require.NoError(t, err)
	require.NotNil(t, latestRun)
	assert.Equal(t, run.RunID, latestRun.RunID)

	results, err := ListModelLabResultsByRun(ctx, run.RunID, "degradation")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, largeSVG, string(results[0].ArtifactContent))

	for _, failedRun := range []ModelLabRun{
		{
			RunID: "run-crossdb-failed", Mode: ModelLabModeBoard, Suite: "degradation",
			Status: ModelLabRunFailed, StartedAt: now - 5, FinishedAt: now,
		},
		{
			RunID: "run-crossdb-canceled", Mode: ModelLabModeBoard, Suite: "degradation",
			Status: ModelLabRunCanceled, StartedAt: now - 3, FinishedAt: now,
		},
	} {
		require.NoError(t, CreateModelLabRun(ctx, &failedRun))
	}

	completedRuns, err := ListCompletedBoardRuns(ctx, "degradation", 10)
	require.NoError(t, err)
	require.Len(t, completedRuns, 3)
	assert.Equal(t, ModelLabRunCanceled, completedRuns[0].Status)
	assert.Equal(t, ModelLabRunFailed, completedRuns[1].Status)
	assert.Equal(t, ModelLabRunSucceeded, completedRuns[2].Status)

	// Expired retention cleanup
	oldRun := &ModelLabRun{
		RunID:      "run-expired-1",
		Mode:       ModelLabModeSelfTest,
		Suite:      "fingerprint",
		UserID:     42,
		Status:     ModelLabRunSucceeded,
		StartedAt:  now - 3600*24*60,
		FinishedAt: now - 3600*24*60,
	}
	require.NoError(t, CreateModelLabRun(ctx, oldRun))
	deletedRuns, err := DeleteExpiredModelLabData(ctx, now-3600*24*30)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deletedRuns)
}

func TestModelLabStorageSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)

	previousDB := DB
	previousMainType := common.MainDatabaseType()
	DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.LogDatabaseType())
	t.Cleanup(func() {
		DB = previousDB
		common.SetDatabaseTypes(previousMainType, common.LogDatabaseType())
		_ = sqlDB.Close()
	})

	runModelLabStorageSuite(t, db, false)
}

func TestModelLabStorageConfiguredDatabases(t *testing.T) {
	tests := []struct {
		name      string
		env       string
		dbType    common.DatabaseType
		dialector func(string) gorm.Dialector
		isMySQL   bool
	}{
		{
			name:   "mysql",
			env:    "TEST_MYSQL_DSN",
			dbType: common.DatabaseTypeMySQL,
			dialector: func(dsn string) gorm.Dialector {
				return mysql.Open(dsn)
			},
			isMySQL: true,
		},
		{
			name:   "postgres",
			env:    "TEST_POSTGRES_DSN",
			dbType: common.DatabaseTypePostgreSQL,
			dialector: func(dsn string) gorm.Dialector {
				return postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
			},
			isMySQL: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dsn := strings.TrimSpace(os.Getenv(tc.env))
			if dsn == "" {
				t.Skip(tc.env + " is not configured")
			}

			prefix := fmt.Sprintf("ml_%x_", time.Now().UnixNano())
			db, err := gorm.Open(tc.dialector(dsn), &gorm.Config{
				NamingStrategy: schema.NamingStrategy{TablePrefix: prefix},
			})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)

			previousDB := DB
			previousMainType := common.MainDatabaseType()
			DB = db
			common.SetDatabaseTypes(tc.dbType, common.LogDatabaseType())
			t.Cleanup(func() {
				_ = db.Migrator().DropTable(&ModelLabResult{}, &ModelLabRun{}, &ModelLabCase{})
				DB = previousDB
				common.SetDatabaseTypes(previousMainType, common.LogDatabaseType())
				_ = sqlDB.Close()
			})

			var ver string
			require.NoError(t, db.Raw("SELECT VERSION()").Scan(&ver).Error)
			t.Logf("%s version: %s", tc.name, ver)

			runModelLabStorageSuite(t, db, tc.isMySQL)
		})
	}
}
