# AI & Document CRUD Guide

## Required Headers
All requests require:
```
X-Tenant-ID: unilus_meta
Authorization: Bearer {jwt_token}
Content-Type: application/json
```

---

## Document CRUD

### List Documents
```
GET /api/v1/documents
```
Response: Array of documents (filtered by role-based visibility)

### Create Document
```
POST /api/v1/documents
Content-Type: multipart/form-data

Fields:
  - file (required)
  - title (required)
  - category_id (optional)
  - department_id (optional)
  - tags (optional, JSON array)
  - retention_days (optional)
```

### Get Document
```
GET /api/v1/documents/{id}
```
Returns 403 if user lacks visibility. Response includes document metadata + file URL.

### Get Document Versions
```
GET /api/v1/documents/{id}/versions
```
Lists all versions of a document with timestamps.

### Delete Document
```
DELETE /api/v1/documents/{id}
```
Soft delete (marks as deleted, preserves audit trail).

---

## AI Intelligence

### Summarize Document
```
POST /api/v1/documents/{id}/summarize
```
Requires: `request_ai_insights` permission

**Response:**
```json
{
  "status": 1,
  "message": "Summary generated",
  "data": {
    "summary": "...",
    "key_points": ["point1", "point2"],
    "doc_type": "invoice|contract|report|other",
    "language": "en|fr|..."
  }
}
```

### Analyze Document
```
POST /api/v1/documents/{id}/analyze
```
Requires: `request_ai_insights` permission

**Response:**
```json
{
  "status": 1,
  "message": "Analysis complete",
  "data": {
    "insights": "...",
    "themes": ["theme1", "theme2"],
    "entities": ["entity1", "entity2"],
    "sentiment": "positive|neutral|negative",
    "action_items": ["action1", "action2"]
  }
}
```

---

## Error Response Format
```json
{
  "status": 0,
  "message": "error description",
  "data": null
}
```

**Common status codes:**
- `200` — Success
- `201` — Created
- `400` — Bad request
- `403` — Forbidden (visibility or permission)
- `404` — Not found
- `503` — AI service unavailable

---

## AI Configuration
Uses **Claude** (`claude-sonnet-4-6`, Anthropic API) by default, with automatic fallback to Gemini (`gemini-2.5-flash`).
Set `CLAUDE_API_KEY` in `.env`. `GEMINI_API_KEY` enables the fallback and voice transcription, which Claude cannot do.
`AI_PROVIDER=gemini` puts Gemini first; `AI_MODEL` then picks the Gemini model.

Supported file types: `.txt`, `.pdf`, `.docx`, `.xlsx`, `.csv`
Max input: 12,000 characters (auto-truncated)
