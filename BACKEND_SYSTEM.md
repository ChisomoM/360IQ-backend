# DIMS Backend - System Documentation

This document provides a technical overview of the DIMS backend architecture, implemented systems, and future roadmap. The primary tenant/brand is Avec.

## 🏛️ Core Architecture

The backend is built using **Go 1.21+** with a focus on performance, multi-tenancy, and strict regional governance.

### 🔌 Tech Stack

- **Web Framework:** Echo (v4)
- **ORM:** GORM (v2) with PostgreSQL
- **Object Storage:** MinIO (S3 compatible)
- **Logger:** Zap (Structured logging)
- **Authentication:** JWT (JSON Web Tokens)
- **Email:** SMTP Integration

### 🏢 Multi-Tenancy Engine

The system uses a **Mixed Multi-tenancy** approach:

- **Meta Database (`uni_meta`):** Stores global tenant information, visual branding configurations, and super-admin accounts.
- **Tenant Databases (e.g., `unilus_meta`):** Each union has its own isolated physical database.
- **Dynamic Onboarding:** Authorized global admins can provision new unions via API. The system creates the DB, runs migrations, seeds roles, and registers the connection in real-time.

---

## 🛠️ Key Implemented Systems

### 1. Hierarchical Governance (RBAC)

We use a **Regional Governance Model** for data isolation:

- **Global Level:** Access to all records nationwide.
- **Provincial Level:** Access restricted to specific provinces.
- **District Level:** Access restricted to assigned districts.
- **Middleware:** `RequirePermission` and `GlobalOnly` ensure that users can only see or modify data within their authorized scope.

### 2. Membership & Staging

New members do not enter the `User` table directly. They are placed in a **JoinApplication (Staging)** table for administrative review. Once approved:

- A `User` record is created.
- A default role (Teacher) is assigned.
- The applicant receives an automated approval email via SMTP.

### 3. Analytics & Reporting

A regional-aware analytics engine provides:

- **Demographics:** Age distribution and Gender splits.
- **Trends:** Month-over-Month (MoM) application growth.
- **Exports:** Regionally scoped CSV exports for administrative deep-dives.

---

## 🌊 Core User Flows

### 1. Membership Registration & Approval

The system uses a staging approach to ensure data quality and verification.

```mermaid
sequenceDiagram
    participant User
    participant AuthHandler
    participant AuthService
    participant MinIO
    participant DB
    participant Admin

    User->>AuthHandler: POST /register (with docs)
    AuthHandler->>AuthService: Register(formData)
    AuthService->>MinIO: Upload NRC/Signature
    AuthService->>DB: Save to JoinApplication (Status: Pending)
    AuthService-->>User: 201 Created (Staged)

    Admin->>DB: List Pending Applications
    Admin->>DB: POST /approve/:id
    DB->>DB: Promote JoinApplication to User record
    DB->>AuthService: Trigger Welcome Email
    AuthService-->>User: Send SMTP Email
```

### 2. Regional Governance & Data Scoping

Data is filtered at the database level using a centralized scoping service.

```mermaid
graph TD
    User([Authenticated User]) --> JWT[JWT Token: Level + Regions]
    JWT --> Middleware{RBAC Middleware}
    Middleware -->|Denied| Forbidden[403 Forbidden]
    Middleware -->|Allowed| Service[Business Service]
    Service --> Scoping[Scoping Helper]
    Scoping -->|Global| QueryAll[SELECT * FROM Users]
    Scoping -->|Provincial| QueryProv[SELECT * WHERE province IN assigned]
    Scoping -->|District| QueryDist[SELECT * WHERE district IN assigned]
    QueryAll --> Result
    QueryProv --> Result
    QueryDist --> Result([JSON Response])
```

### 3. Dynamic Tenant Onboarding

Adding a new union is a fully automated one-step process.

```mermaid
sequenceDiagram
    participant SuperAdmin
    participant TenantHandler
    participant TenantService
    participant MetaDB
    participant Postgres
    participant DBManager

    SuperAdmin->>TenantHandler: POST /tenants/onboard
    TenantHandler->>TenantService: Onboard(Name, DBName)
    TenantService->>Postgres: CREATE DATABASE db_name
    TenantService->>MetaDB: Register Tenant in uni_meta
    TenantService->>DBManager: Hot-register Connection
    TenantService->>TenantDB: Run Migrations & Seed Roles
    TenantService-->>SuperAdmin: 201 Created (Union Live)
```

---

## 📂 Directory Structure

- `/cmd`: Entry points (usually handled by `main.go`).
- `/config`: Configuration loading and validation via environment variables.
- `/db`: Database manager, connection pool handling, migrations, and seeding logic.
- `/handlers`: HTTP request handlers (controllers).
- `/middleware`: Authentication, Multi-Tenancy resolution, RBAC, and Audit logging.
- `/models`: GORM structures for both Meta and Tenant databases.
- `/pkg`: Internal utilities (e.g., standardized API response wrappers).
- `/routes`: Route definitions grouped by module (Auth, Users, Roles, etc.).
- `/services`: Core business logic layer (stateless service pattern).
- `/utils`: Helper functions (Referral code generation, string manipulation).

---

## 🚀 Future Considerations

The following phases are planned for subsequent development cycles:

### 1. Advanced Security & Access

- **Multi-Factor Authentication (2FA):** Implementing TOTP (Google Authenticator) for administrative roles.
- **Session Management:** Refresh token rotation and remote session termination.
- **Security Audit:** Automated malware scanning for document uploads (MinIO integration).

### 2. Communication & Automation

- **Unified Notifications:** An in-app notification center coupled with SMS provider integration.
- **Workflow Templates:** Customizing the approval chain (e.g., requiring 2 approvals for certain provinces).

### 3. Performance & Scale

- **Caching Layer:** Moving frequent regional stats and session data to Redis.
- **Database Optimization:** Read-replicas for heavy reporting queries.

### 4. Integration & Compliance

- **API Documentation:** Automated Swagger/OpenAPI documentation.
- **Webhook System:** Notifying external partner systems (e.g., insurance providers) of new member enrollments.
- **Data Privacy:** Implementing automated data anonymization for compliance.

---

**Current Project Status:** Production-ready Core (Phases 1-6 & 11)  
**Last Updated:** January 12, 2026
