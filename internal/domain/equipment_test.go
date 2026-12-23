package domain

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestEquipmentSeededGlobalCatalog(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	trainerCookie, _ := devLoginCookie(t, authSvc, "coach-seed@example.com", "Coach Seed", "admin")

	rec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment", trainerCookie, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET /api/fitness/equipment, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Catalog []EquipmentCatalogView `json:"catalog"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}

	requiredNames := []string{
		"Dumbbells",
		"Kettlebell",
		"Barbell",
		"Jump Rope",
		"Exercise Mat",
		"Adjustable Bench",
		"Cable Machine",
		"Pull-Up Bar",
		"Squat Rack",
		"Resistance Bands",
	}
	for _, want := range requiredNames {
		found := false
		for _, item := range resp.Catalog {
			if item.Scope == "global" && strings.Contains(strings.ToLower(item.Name), strings.ToLower(want)) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected seeded global equipment matching %q in catalog (%d items)", want, len(resp.Catalog))
		}
	}
}

func TestEquipmentTrainerGlobalAndPrivateCreation(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	trainerA, _ := devLoginCookie(t, authSvc, "coach-a-eq@example.com", "Coach A", "admin")
	trainerB, _ := devLoginCookie(t, authSvc, "coach-b-eq@example.com", "Coach B", "admin")

	// Trainer A creates one Global item and one Private item.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment", trainerA, map[string]any{
		"name":        "Sled / Prowler",
		"category":    "Conditioning",
		"description": "Push/pull turf sled",
		"scope":       "global",
		"brand_photos": []map[string]string{
			{"asset_id": "asset-sled-1", "brand": "Rogue", "caption": "Dog Sled 1.2"},
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 global create, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment", trainerA, map[string]any{
		"name":        "Coach A Custom Belt Squat",
		"category":    "Machines",
		"description": "Private studio prototype",
		"scope":       "private",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 private create, got %d: %s", rec.Code, rec.Body.String())
	}

	// Trainer A sees both.
	recA := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment", trainerA, nil)
	var respA struct {
		Catalog []EquipmentCatalogView `json:"catalog"`
	}
	if err := json.Unmarshal(recA.Body.Bytes(), &respA); err != nil {
		t.Fatalf("decode A: %v", err)
	}
	var aHasGlobal, aHasPrivate bool
	for _, it := range respA.Catalog {
		if it.Name == "Sled / Prowler" && it.Scope == "global" && len(it.BrandPhotos) == 1 {
			aHasGlobal = true
		}
		if it.Name == "Coach A Custom Belt Squat" && it.Scope == "private" {
			aHasPrivate = true
		}
	}
	if !aHasGlobal || !aHasPrivate {
		t.Fatalf("expected Trainer A to see both global and private items (global=%v, private=%v)", aHasGlobal, aHasPrivate)
	}

	// Trainer B sees the Global item, NOT Trainer A's Private item.
	recB := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment", trainerB, nil)
	var respB struct {
		Catalog []EquipmentCatalogView `json:"catalog"`
	}
	if err := json.Unmarshal(recB.Body.Bytes(), &respB); err != nil {
		t.Fatalf("decode B: %v", err)
	}
	var bHasGlobal, bHasPrivate bool
	for _, it := range respB.Catalog {
		if it.Name == "Sled / Prowler" {
			bHasGlobal = true
		}
		if it.Name == "Coach A Custom Belt Squat" {
			bHasPrivate = true
		}
	}
	if !bHasGlobal {
		t.Fatal("expected Trainer B to see Global Sled / Prowler")
	}
	if bHasPrivate {
		t.Fatal("Trainer B must NOT see Trainer A's private equipment")
	}
}

func TestEquipmentTrainerPrivateOverrideIsolation(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	trainerA, _ := devLoginCookie(t, authSvc, "coach-ovr-a@example.com", "Coach Alpha", "admin")
	trainerB, _ := devLoginCookie(t, authSvc, "coach-ovr-b@example.com", "Coach Beta", "admin")

	// Trainer A overrides Global "eqcat-dumbbells" privately.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment/eqcat-dumbbells/override", trainerA, map[string]any{
		"name":        "Hex Rubber Dumbbells (5-75 lb)",
		"description": "Trainer Alpha studio standard dumbbells",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 override, got %d: %s", rec.Code, rec.Body.String())
	}
	var ovr EquipmentCatalogView
	if err := json.Unmarshal(rec.Body.Bytes(), &ovr); err != nil {
		t.Fatalf("decode override: %v", err)
	}
	if ovr.Scope != "override" || ovr.OverridesGlobalID != "eqcat-dumbbells" {
		t.Fatalf("unexpected override payload: %+v", ovr)
	}

	// Trainer A's catalog replaces global eqcat-dumbbells with the private override (no duplicate!).
	recA := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment", trainerA, nil)
	var respA struct {
		Catalog []EquipmentCatalogView `json:"catalog"`
	}
	_ = json.Unmarshal(recA.Body.Bytes(), &respA)
	var aSawOverride, aSawRawGlobal bool
	for _, it := range respA.Catalog {
		if it.ID == ovr.ID && it.Name == "Hex Rubber Dumbbells (5-75 lb)" && it.Scope == "override" {
			aSawOverride = true
		}
		if it.ID == "eqcat-dumbbells" {
			aSawRawGlobal = true
		}
	}
	if !aSawOverride || aSawRawGlobal {
		t.Fatalf("expected Trainer A to see private override instead of raw global (override=%v, rawGlobal=%v)", aSawOverride, aSawRawGlobal)
	}

	// Trainer B still sees the original unmodified Global eqcat-dumbbells!
	recB := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment", trainerB, nil)
	var respB struct {
		Catalog []EquipmentCatalogView `json:"catalog"`
	}
	_ = json.Unmarshal(recB.Body.Bytes(), &respB)
	var bSawOriginalGlobal, bSawOverride bool
	for _, it := range respB.Catalog {
		if it.ID == "eqcat-dumbbells" && it.Name == "Dumbbells" && it.Scope == "global" {
			bSawOriginalGlobal = true
		}
		if it.ID == ovr.ID || it.Name == "Hex Rubber Dumbbells (5-75 lb)" {
			bSawOverride = true
		}
	}
	if !bSawOriginalGlobal || bSawOverride {
		t.Fatalf("expected Trainer B to see unmodified global item only (orig=%v, ovr=%v)", bSawOriginalGlobal, bSawOverride)
	}

	// Deleting Trainer A's override reverts Trainer A back to the original global item.
	delRec := doAuthRequest(t, mux, http.MethodDelete, "/api/fitness/equipment/"+ovr.ID, trainerA, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting override, got %d: %s", delRec.Code, delRec.Body.String())
	}
	recA2 := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment", trainerA, nil)
	var respA2 struct {
		Catalog []EquipmentCatalogView `json:"catalog"`
	}
	_ = json.Unmarshal(recA2.Body.Bytes(), &respA2)
	reverted := false
	for _, it := range respA2.Catalog {
		if it.ID == "eqcat-dumbbells" && it.Scope == "global" {
			reverted = true
		}
	}
	if !reverted {
		t.Fatal("expected deleting override to restore global eqcat-dumbbells for Trainer A")
	}
}

func TestEquipmentAdditiveGlobalContribution(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	trainerA, _ := devLoginCookie(t, authSvc, "coach-contrib-a@example.com", "Coach One", "admin")
	trainerB, _ := devLoginCookie(t, authSvc, "coach-contrib-b@example.com", "Coach Two", "admin")

	// Trainer A contributes a brand variation photo and trainer comment directly to Global eqcat-kettlebell.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment/eqcat-kettlebell/contribute", trainerA, map[string]any{
		"brand":    "Kettlebell Kings",
		"caption":  "Powder Coat 16 kg",
		"asset_id": "asset-kb-kings-1",
		"comment":  "Check wrist alignment in rack position.",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 contribute, got %d: %s", rec.Code, rec.Body.String())
	}
	var updated EquipmentCatalogView
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode contribute: %v", err)
	}
	if updated.Scope != "global" || updated.ID != "eqcat-kettlebell" {
		t.Fatalf("additive contribution must not fork global item: %+v", updated)
	}

	// Trainer B sees the contributed brand photo and comment on the Global item.
	recB := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment", trainerB, nil)
	var respB struct {
		Catalog []EquipmentCatalogView `json:"catalog"`
	}
	_ = json.Unmarshal(recB.Body.Bytes(), &respB)
	var verified bool
	for _, it := range respB.Catalog {
		if it.ID == "eqcat-kettlebell" {
			if len(it.BrandPhotos) == 1 &&
				it.BrandPhotos[0].Brand == "Kettlebell Kings" &&
				it.BrandPhotos[0].AssetID == "asset-kb-kings-1" &&
				len(it.Comments) == 1 &&
				it.Comments[0].TrainerName == "Coach One" &&
				strings.Contains(it.Comments[0].Text, "wrist alignment") {
				verified = true
			}
		}
	}
	if !verified {
		t.Fatal("expected Trainer B to see Trainer A's additive brand photo and comment on global kettlebell")
	}
}

func TestEquipmentClientForbiddenDirectPublish(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	clientCookie, _ := devLoginCookie(t, authSvc, "client-forbid@example.com", "Alex Client", "member")

	// Client cannot directly publish equipment.
	rec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment", clientCookie, map[string]any{
		"name":     "Hack Squat",
		"category": "Machines",
		"scope":    "global",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for client direct publish, got %d: %s", rec.Code, rec.Body.String())
	}

	// Client cannot override global equipment.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment/eqcat-dumbbells/override", clientCookie, map[string]any{
		"name": "Client Override",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for client override, got %d", rec.Code)
	}

	// Client cannot contribute directly to global equipment.
	rec = doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment/eqcat-dumbbells/contribute", clientCookie, map[string]any{
		"comment": "Client comment",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for client contribute, got %d", rec.Code)
	}
}

func TestEquipmentClientAIScanToTrainerReviewQueue(t *testing.T) {
	mux, _, _, _, authSvc := newTestStack(t)
	trainerCookie, _ := devLoginCookie(t, authSvc, "coach-review@example.com", "Coach Review", "admin")

	// Trainer pre-adds client so client is linked on login.
	invRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/clients/invite", trainerCookie, map[string]any{
		"display_name": "Morgan Lee",
		"email":        "morgan-eq@example.com",
	})
	if invRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 invite, got %d: %s", invRec.Code, invRec.Body.String())
	}
	clientCookie, clientUser := devLoginCookie(t, authSvc, "morgan-eq@example.com", "Morgan Lee", "member")
	// Trigger auto-assign profile load.
	_ = doAuthRequest(t, mux, http.MethodGet, "/api/fitness/summary", clientCookie, nil)

	// 1. Client uploads gym photos/video -> AI scan creates pending items in Trainer Review Queue.
	scanRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment/scan", clientCookie, map[string]any{
		"media_asset_ids": []string{"asset-gym-photo-1", "asset-gym-photo-2"},
		"notes":           "Home garage gym walkthrough",
	})
	if scanRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 scan, got %d: %s", scanRec.Code, scanRec.Body.String())
	}
	var scanResp struct {
		Status      string                    `json:"status"`
		Submissions []EquipmentSubmissionView `json:"submissions"`
	}
	if err := json.Unmarshal(scanRec.Body.Bytes(), &scanResp); err != nil {
		t.Fatalf("decode scan: %v", err)
	}
	if scanResp.Status != "pending_review" || len(scanResp.Submissions) < 3 {
		t.Fatalf("expected >=3 pending_review submissions from fallback AI scan, got status=%q count=%d", scanResp.Status, len(scanResp.Submissions))
	}

	// Client's confirmed equipment list must still be empty until trainer reviews.
	eqBefore := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment", clientCookie, nil)
	var beforeResp struct {
		Equipment []EquipmentItem `json:"equipment"`
	}
	_ = json.Unmarshal(eqBefore.Body.Bytes(), &beforeResp)
	if len(beforeResp.Equipment) != 0 {
		t.Fatalf("expected 0 confirmed client equipment before trainer review, got %d", len(beforeResp.Equipment))
	}

	// 2. Trainer fetches review queue.
	qRec := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment/submissions", trainerCookie, nil)
	if qRec.Code != http.StatusOK {
		t.Fatalf("expected 200 submissions, got %d: %s", qRec.Code, qRec.Body.String())
	}
	var qResp struct {
		Submissions  []EquipmentSubmissionView `json:"submissions"`
		PendingCount int                       `json:"pending_count"`
	}
	if err := json.Unmarshal(qRec.Body.Bytes(), &qResp); err != nil {
		t.Fatalf("decode submissions: %v", err)
	}
	if qResp.PendingCount < 3 || len(qResp.Submissions) < 3 {
		t.Fatalf("expected >=3 pending submissions for trainer, got pending=%d len=%d", qResp.PendingCount, len(qResp.Submissions))
	}

	// Locate the dumbbell match, bench match, and bands match.
	var dbSub, benchSub, bandsSub *EquipmentSubmissionView
	for i := range qResp.Submissions {
		sub := &qResp.Submissions[i]
		lower := strings.ToLower(sub.AISuggestedName)
		switch {
		case strings.Contains(lower, "dumbbell"):
			dbSub = sub
		case strings.Contains(lower, "bench"):
			benchSub = sub
		case strings.Contains(lower, "band"):
			bandsSub = sub
		}
	}
	if dbSub == nil || benchSub == nil || bandsSub == nil {
		t.Fatalf("expected dumbbell, bench, and bands submissions, got: %+v", qResp.Submissions)
	}
	if dbSub.MatchedEquipmentID != "eqcat-dumbbells" {
		t.Fatalf("expected AI matcher to suggest eqcat-dumbbells, got %q", dbSub.MatchedEquipmentID)
	}

	// Client cannot decide their own submission.
	forbidDecide := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment/submissions/"+dbSub.ID+"/decide", clientCookie, map[string]any{
		"action": "merge",
	})
	if forbidDecide.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for client deciding submission, got %d", forbidDecide.Code)
	}

	// 3. Trainer MERGES dumbbell submission into Global eqcat-dumbbells, attaching client's brand photos.
	mergeRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment/submissions/"+dbSub.ID+"/decide", trainerCookie, map[string]any{
		"action":              "merge",
		"target_equipment_id": "eqcat-dumbbells",
		"brand":               "Bowflex SelectTech",
		"caption":             "5-52.5 lb adjustable pair",
	})
	if mergeRec.Code != http.StatusOK {
		t.Fatalf("expected 200 merge, got %d: %s", mergeRec.Code, mergeRec.Body.String())
	}
	var mergeResp struct {
		Submission      EquipmentSubmissionView `json:"submission"`
		CatalogItem     EquipmentCatalogView    `json:"catalog_item"`
		ClientEquipment EquipmentItem           `json:"client_equipment"`
	}
	if err := json.Unmarshal(mergeRec.Body.Bytes(), &mergeResp); err != nil {
		t.Fatalf("decode merge: %v", err)
	}
	if mergeResp.Submission.Status != "merged" {
		t.Fatalf("expected merged status, got %q", mergeResp.Submission.Status)
	}
	if len(mergeResp.CatalogItem.BrandPhotos) < 2 {
		t.Fatalf("expected client's 2 media assets attached as brand photos on global dumbbells, got %d", len(mergeResp.CatalogItem.BrandPhotos))
	}
	if mergeResp.ClientEquipment.ClientID != clientUser.ID || mergeResp.ClientEquipment.CatalogID != "eqcat-dumbbells" {
		t.Fatalf("unexpected client equipment after merge: %+v", mergeResp.ClientEquipment)
	}

	// 4. Trainer APPROVES bench submission as a NEW Private equipment item with edited name.
	approveRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment/submissions/"+benchSub.ID+"/decide", trainerCookie, map[string]any{
		"action":   "approve_new",
		"scope":    "private",
		"name":     "REP AB-3100 Adjustable Bench",
		"category": "Benches & Racks",
		"details":  "Client's home garage incline bench",
		"brand":    "REP Fitness",
	})
	if approveRec.Code != http.StatusOK {
		t.Fatalf("expected 200 approve_new, got %d: %s", approveRec.Code, approveRec.Body.String())
	}
	var approveResp struct {
		Submission      EquipmentSubmissionView `json:"submission"`
		CatalogItem     EquipmentCatalogView    `json:"catalog_item"`
		ClientEquipment EquipmentItem           `json:"client_equipment"`
	}
	if err := json.Unmarshal(approveRec.Body.Bytes(), &approveResp); err != nil {
		t.Fatalf("decode approve_new: %v", err)
	}
	if approveResp.Submission.Status != "approved" || approveResp.CatalogItem.Scope != "private" || approveResp.CatalogItem.Name != "REP AB-3100 Adjustable Bench" {
		t.Fatalf("unexpected approve_new result: %+v", approveResp)
	}

	// 5. Trainer DELETES bands submission.
	delRec := doAuthRequest(t, mux, http.MethodPost, "/api/fitness/equipment/submissions/"+bandsSub.ID+"/decide", trainerCookie, map[string]any{
		"action": "delete",
	})
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 delete submission, got %d: %s", delRec.Code, delRec.Body.String())
	}

	// 6. Verify Trainer queue now has 0 pending items and Client sees 2 confirmed equipment items + 2 reviewed submissions.
	qAfter := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment/submissions", trainerCookie, nil)
	var qAfterResp struct {
		Submissions  []EquipmentSubmissionView `json:"submissions"`
		PendingCount int                       `json:"pending_count"`
	}
	_ = json.Unmarshal(qAfter.Body.Bytes(), &qAfterResp)
	if qAfterResp.PendingCount != 0 || len(qAfterResp.Submissions) != 0 {
		t.Fatalf("expected 0 pending submissions after decisions, got pending=%d len=%d", qAfterResp.PendingCount, len(qAfterResp.Submissions))
	}

	clientAfter := doAuthRequest(t, mux, http.MethodGet, "/api/fitness/equipment", clientCookie, nil)
	var clientAfterResp struct {
		Equipment   []EquipmentItem           `json:"equipment"`
		Submissions []EquipmentSubmissionView `json:"submissions"`
	}
	_ = json.Unmarshal(clientAfter.Body.Bytes(), &clientAfterResp)
	if len(clientAfterResp.Equipment) != 2 {
		t.Fatalf("expected client to have 2 confirmed equipment items, got %d", len(clientAfterResp.Equipment))
	}
	if len(clientAfterResp.Submissions) != 2 {
		t.Fatalf("expected client to see 2 remaining submission statuses (merged + approved), got %d", len(clientAfterResp.Submissions))
	}
}
