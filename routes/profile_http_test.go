package routes

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"backend/models"

	"github.com/google/uuid"
)

// jsonOf decodes a response body into a generic map.
func jsonOf(t *testing.T, body string) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("bad json: %s", body)
	}
	return m
}

func dig(m map[string]interface{}, path ...string) interface{} {
	var cur interface{} = m
	for _, p := range path {
		mm, ok := cur.(map[string]interface{})
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

// TestProfileEndpointsEndToEndOverHTTP drives the real handlers through the
// router: create with duplicate checks, edits, links, job change, timeline,
// documents, merge and undo (including a refused undo), and masked reads.
func TestProfileEndpointsEndToEndOverHTTP(t *testing.T) {
	r := newRouteEnv(t)
	post := func(path, body string, want int) map[string]interface{} {
		t.Helper()
		code, resp := r.do("POST", "/api/v1/profiles"+path, "admin", body)
		if code != want {
			t.Fatalf("POST %s: want %d got %d %s", path, want, code, resp)
		}
		return jsonOf(t, resp)
	}
	put := func(path, body string) map[string]interface{} {
		t.Helper()
		code, resp := r.do("PUT", "/api/v1/profiles"+path, "admin", body)
		if code != http.StatusOK {
			t.Fatalf("PUT %s: %d %s", path, code, resp)
		}
		return jsonOf(t, resp)
	}
	get := func(path string) map[string]interface{} {
		t.Helper()
		code, resp := r.do("GET", "/api/v1/profiles"+path, "admin", "")
		if code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, code, resp)
		}
		return jsonOf(t, resp)
	}

	// companies
	alpha := post("/companies", `{"name":"Alpha Ltd","domain":"alpha.example.com"}`, 201)
	alphaID := dig(alpha, "data", "company", "id").(string)
	beta := post("/companies", `{"name":"Beta Mining Ltd","website":"https://beta.example.com"}`, 201)
	betaID := dig(beta, "data", "company", "id").(string)
	upd := put("/companies/"+alphaID, `{"industry":"Mining","aliases":["Alpha Copper"],"sites":[{"name":"HQ","address":"Plot 1","district":"Kitwe"}],"relationship_stage":"CUSTOMER","parent_id":"`+betaID+`","phone":"0977000111"}`)
	if dig(upd, "data", "industry") != "Mining" || dig(upd, "data", "relationship_stage") != "CUSTOMER" || dig(upd, "data", "parent_name") != "Beta Mining Ltd" {
		t.Fatalf("company update: %v", upd)
	}
	dup := post("/companies", `{"name":"Alpha Limited"}`, 200)
	if dig(dup, "data", "outcome") != "POSSIBLE_DUPLICATES" {
		t.Fatalf("expected possible duplicate: %v", dup)
	}
	same := post("/companies", `{"name":"Something Else","website":"alpha.example.com"}`, 200)
	if dig(same, "data", "outcome") != "LINKED_EXISTING" || dig(same, "data", "company", "id") != alphaID {
		t.Fatalf("same domain must link: %v", same)
	}

	// people
	ann := post("/people", `{"first_name":"Ann","last_name":"One","email":"ann@alpha.example.com","phone":"0977123456","company_id":"`+alphaID+`","title":"Buyer"}`, 201)
	annID := dig(ann, "data", "person", "id").(string)
	p := put("/people/"+annID, `{"title":"Head of Procurement","interests":["safety","tools"],"buying_role":"DECISION_MAKER","notes":"met at expo"}`)
	if dig(p, "data", "title") != "Head of Procurement" || dig(p, "data", "buying_role") != "DECISION_MAKER" {
		t.Fatalf("person update: %v", p)
	}
	if code, resp := r.do("PUT", "/api/v1/profiles/people/"+annID, "admin", `{"buying_role":"WIZARD"}`); code != http.StatusBadRequest {
		t.Fatalf("invalid enum must be a 400, got %d %s", code, resp)
	}
	linked := post("/people", `{"first_name":"A.","last_name":"One","email":"ANN@alpha.example.com"}`, 200)
	if dig(linked, "data", "outcome") != "LINKED_EXISTING" {
		t.Fatalf("strong match: %v", linked)
	}
	poss := post("/people", `{"first_name":"Anne","last_name":"One","email":"other@example.com"}`, 200)
	if dig(poss, "data", "outcome") != "POSSIBLE_DUPLICATES" {
		t.Fatalf("possible: %v", poss)
	}
	post("/people", `{"first_name":"Anne","last_name":"One","email":"other@example.com","confirm_create":true}`, 201)
	check := post("/people/check-duplicates", `{"first_name":"Ann","last_name":"One"}`, 200)
	if dig(check, "data", "level") == "NONE" {
		t.Fatalf("duplicate check should find Ann: %v", check)
	}

	// links, job change, timeline
	post("/people/"+annID+"/links", `{"company_id":"`+betaID+`","title":"Adviser"}`, 201)
	links := dig(get("/people/"+annID), "data", "links").([]interface{})
	if len(links) != 2 {
		t.Fatalf("two links expected: %v", links)
	}
	if code, _ := r.do("POST", "/api/v1/profiles/people/"+annID+"/job-change", "admin", `{"new_company_id":"`+betaID+`"}`); code != http.StatusBadRequest {
		t.Fatalf("job change to a company they are already active at is refused, got %d", code)
	}
	gammaID := dig(post("/companies", `{"name":"Gamma Traders Ltd"}`, 201), "data", "company", "id").(string)
	jc := post("/people/"+annID+"/job-change", `{"new_company_id":"`+gammaID+`","title":"Director","start_date":"2026-05-01"}`, 200)
	if dig(jc, "data", "company_name") != "Gamma Traders Ltd" {
		t.Fatalf("job change: %v", jc)
	}
	post("/people/"+annID+"/timeline", `{"kind":"CALL","summary":"Discussed the tender","company_id":"`+gammaID+`"}`, 201)
	tl := get("/people/" + annID + "/timeline")
	if dig(tl, "data", "total").(float64) < 3 {
		t.Fatalf("timeline: %v", tl)
	}
	if _, resp := r.do("POST", "/api/v1/profiles/people/"+annID+"/timeline", "admin", `{"kind":"MERGE","summary":"x"}`); !strings.Contains(resp, "invalid") {
		t.Fatalf("service-only kinds are refused: %s", resp)
	}
	cp := get("/companies/" + alphaID + "/people?include_former=true")
	if len(dig(cp, "data").([]interface{})) == 0 {
		t.Fatalf("company keeps the former connection: %v", cp)
	}
	activeLinkID := ""
	for _, l := range dig(get("/people/"+annID), "data", "links").([]interface{}) {
		lm := l.(map[string]interface{})
		if lm["active"] == true && lm["company_id"] == betaID {
			activeLinkID = lm["id"].(string)
		}
	}
	put("/links/"+activeLinkID, `{"end_date":"2026-06-01","title":"Adviser (ended)"}`)

	// documents
	admin := r.users["admin"]
	doc := models.Document{TenantBaseModel: models.TenantBaseModel{TenantID: routeTenant}, OwnerID: admin.ID, CreatedByID: admin.ID, Title: "Contract", DocumentType: "contract", FilePath: "x", FileName: "c.pdf", VisibilityLevel: "public"}
	r.db.Create(&doc)
	post("/companies/"+alphaID+"/documents", `{"document_id":"`+doc.ID.String()+`"}`, 201)
	if docs := dig(get("/companies/"+alphaID+"/documents"), "data").([]interface{}); len(docs) != 1 {
		t.Fatalf("linked document listed: %v", docs)
	}
	if code, _ := r.do("DELETE", "/api/v1/profiles/companies/"+alphaID+"/documents/"+doc.ID.String(), "admin", ""); code != http.StatusOK {
		t.Fatalf("unlink: %d", code)
	}
	for _, kind := range []string{"deals", "contracts"} {
		d := get("/companies/" + alphaID + "/" + kind)
		if dig(d, "data", "module_available") != false || len(dig(d, "data", "items").([]interface{})) != 0 {
			t.Fatalf("%s must be an honest empty list: %v", kind, d)
		}
	}

	// merge and undo
	dupID := dig(post("/people", `{"first_name":"Ann","last_name":"One","email":"ann.second@example.com","confirm_create":true}`, 201), "data", "person", "id").(string)
	m := post("/merges", `{"entity_type":"PERSON","survivor_id":"`+annID+`","merged_id":"`+dupID+`"}`, 201)
	mergeID := dig(m, "data", "id").(string)
	if code, _ := r.do("GET", "/api/v1/profiles/people/"+dupID, "admin", ""); code != http.StatusNotFound {
		t.Fatalf("merged person is gone from the API, got %d", code)
	}
	if mm := get("/merges/" + mergeID); dig(mm, "data", "snapshot") == nil {
		t.Fatalf("merge detail includes the snapshot: %v", mm)
	}
	post("/merges/"+mergeID+"/undo", ``, 200)
	if code, _ := r.do("GET", "/api/v1/profiles/people/"+dupID, "admin", ""); code != http.StatusOK {
		t.Fatalf("undo brings the person back, got %d", code)
	}
	cm := post("/merges", `{"entity_type":"COMPANY","survivor_id":"`+alphaID+`","merged_id":"`+gammaID+`"}`, 201)
	post("/merges/"+dig(cm, "data", "id").(string)+"/undo", ``, 200)
	if code, _ := r.do("POST", "/api/v1/profiles/merges", "admin", `{"entity_type":"PERSON","survivor_id":"`+annID+`","merged_id":"`+annID+`"}`); code != http.StatusBadRequest {
		t.Fatalf("merging a record with itself is a 400, got %d", code)
	}
	// an undo that would lose later edits is a 409 with a readable message
	dup2 := dig(post("/people", `{"first_name":"Ann","last_name":"One","email":"ann.third@example.com","confirm_create":true}`, 201), "data", "person", "id").(string)
	m2 := post("/merges", `{"entity_type":"PERSON","survivor_id":"`+annID+`","merged_id":"`+dup2+`"}`, 201)
	put("/people/"+annID, `{"title":"Edited after the merge"}`)
	code, resp := r.do("POST", "/api/v1/profiles/merges/"+dig(m2, "data", "id").(string)+"/undo", "admin", "")
	if code != http.StatusConflict || !strings.Contains(resp, "edited after the merge") {
		t.Fatalf("unsafe undo must be a 409 with a clear message: %d %s", code, resp)
	}

	// the non-privileged user reads everything masked through the same API
	_, body := r.do("GET", "/api/v1/profiles/people/"+annID, "user", "")
	if strings.Contains(body, "ann@alpha.example.com") || strings.Contains(body, "met at expo") || strings.Contains(body, "0977123456") {
		t.Fatalf("user sees masked values only: %s", body)
	}
	if code, _ := r.do("POST", "/api/v1/profiles/merges", "user", `{"entity_type":"PERSON","survivor_id":"`+annID+`","merged_id":"`+dupID+`"}`); code != http.StatusForbidden {
		t.Fatalf("merge needs profiles.merge, got %d", code)
	}
	// malformed ids are 400, unknown ids 404
	if code, _ := r.do("GET", "/api/v1/profiles/people/not-a-uuid", "admin", ""); code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", code)
	}
	if code, _ := r.do("GET", "/api/v1/profiles/people/"+uuid.NewString(), "admin", ""); code != http.StatusNotFound {
		t.Fatalf("unknown id: %d", code)
	}
}
