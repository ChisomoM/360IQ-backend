#!/usr/bin/env pwsh

# 360IQ Development Environment Startup Script
# This script starts all development services (Backend, Frontend, PostgreSQL, MinIO)

$ErrorActionPreference = "Stop"

Write-Host " Starting 360IQ Development Environment..." -ForegroundColor Green
Write-Host "================================================" -ForegroundColor Cyan

# Check if docker is installed
try {
    $dockerVersion = docker --version
    Write-Host "[Pass] Docker found: $dockerVersion" -ForegroundColor Green
} catch {
    Write-Host "[Fail] Docker is not installed. Please install Docker first." -ForegroundColor Red
    exit 1
}

# Create docker directory if it doesn't exist
if (-not (Test-Path "docker")) {
    New-Item -ItemType Directory -Path "docker" -Force | Out-Null
}

# Create .env.dev if it doesn't exist
if (-not (Test-Path ".env.dev")) {
    Write-Host "Creating .env.dev file..." -ForegroundColor Yellow

$envContent = @"
DB_PASSWORD=360iq_dev_pass_12345
MINIO_ACCESS_KEY=360iqadmin
MINIO_SECRET_KEY=360iqadmin123
JWT_SECRET=dev_jwt_secret_12345_change_me_to_random_string
SMTP_HOST=smtp.gmail.com
SMTP_PORT=587
SMTP_USERNAME=your_email@gmail.com
SMTP_PASSWORD=your_app_password
SMTP_FROM_EMAIL=noreply@360iq.dev
"@

    Set-Content -Path ".env.dev" -Value $envContent
}

# Create init-meta.sql if it doesn't exist
if (-not (Test-Path "docker/init-meta.sql")) {

    Write-Host "Creating database initialization script..." -ForegroundColor Yellow

$sqlContent = @"
-- Initialize 360IQ Meta Database Only
CREATE DATABASE "360iq_meta"
  ENCODING 'UTF8' 
  LC_COLLATE 'en_US.UTF-8' 
  LC_CTYPE 'en_US.UTF-8';

\c "360iq_meta"

CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
CREATE EXTENSION IF NOT EXISTS "pgcrypto";

GRANT ALL PRIVILEGES ON DATABASE "360iq_meta" TO "360iq_user";
GRANT ALL PRIVILEGES ON SCHEMA public TO "360iq_user";
"@

    Set-Content -Path "docker/init-meta.sql" -Value $sqlContent
}

# Build Docker images
Write-Host "Building Docker images (this may take a few minutes)..." -ForegroundColor Cyan
docker-compose -f docker-compose.dev.yml build

if ($LASTEXITCODE -ne 0) {
    Write-Host "[Fail] Failed to build Docker images" -ForegroundColor Red
    exit 1
}

# Start services
Write-Host "Starting services..." -ForegroundColor Green
docker-compose -f docker-compose.dev.yml up -d

Write-Host ""
Write-Host "================================================" -ForegroundColor Cyan
Write-Host "360IQ Development Environment Started!" -ForegroundColor Green
Write-Host "================================================" -ForegroundColor Cyan
Write-Host ""

Write-Host "ENDPOINTS:" -ForegroundColor Yellow
Write-Host "Frontend:      http://localhost:3073"
Write-Host "Backend:       http://localhost:8091/api/v1"
Write-Host "MinIO (API):   http://localhost:9071"
Write-Host "MinIO (Web):   http://localhost:9161 (360iqadmin / 360iqadmin123)"
Write-Host "PostgreSQL:    localhost:5473 (360iq_user / 360iq_dev_pass_12345)"
Write-Host ""

Write-Host "USEFUL COMMANDS:" -ForegroundColor Yellow
Write-Host "View logs:     docker-compose -f docker-compose.dev.yml logs -f"
Write-Host "Backend logs:  docker-compose -f docker-compose.dev.yml logs -f backend-dev"
Write-Host "Stop services: docker-compose -f docker-compose.dev.yml down"
Write-Host "Restart:       docker-compose -f docker-compose.dev.yml restart"
Write-Host ""

Write-Host "NEXT STEPS:" -ForegroundColor Yellow
Write-Host "1. Wait 10 seconds for services to initialize"
Write-Host "2. Visit http://localhost:3073"
Write-Host "3. Create a new tenant via API"
Write-Host "4. Login with the admin credentials"
Write-Host ""

Write-Host "CREATE A NEW TENANT:" -ForegroundColor Yellow

@"
# PowerShell

`$body = @{
    name = "ZAMU"
    db_name = "360iq_uat"
    admin_email = "admin@zamu.org"
    admin_password = "SecurePass123!"
} | ConvertTo-Json

Invoke-WebRequest `
    -Uri "http://localhost:8091/api/v1/tenants/onboard" `
    -Method POST `
    -ContentType "application/json" `
    -Body `$body
"@ | Write-Host -ForegroundColor Green

Write-Host ""
Write-Host "================================================" -ForegroundColor Cyan

# Wait for backend to be ready
Write-Host ""
Write-Host "Waiting for backend to be ready..." -ForegroundColor Cyan

$maxAttempts = 30
$attempt = 0

do {

    try {

        $response = Invoke-WebRequest `
            -Uri "http://localhost:8091/api/v1/health" `
            -Headers @{ "X-Tenant-ID" = "360iq_meta" } `
            -ErrorAction Stop

        Write-Host "Backend is ready!" -ForegroundColor Green
        break

    } catch {

        $attempt++

        if ($attempt -le $maxAttempts) {

            Write-Host "Attempt $attempt/$maxAttempts..."
            Start-Sleep -Seconds 1

        } else {

            Write-Host "Backend did not become ready in time" -ForegroundColor Red
            break
        }
    }

} while ($attempt -lt $maxAttempts)

Write-Host ""
docker-compose -f docker-compose.dev.yml ps

Write-Host ""
Write-Host "Ready to go! Open http://localhost:3073 in your browser" -ForegroundColor Green