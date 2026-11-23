#!/usr/bin/env pwsh

# 360IQ UAT Environment Startup Script
# This script starts all UAT services (Backend, Frontend, PostgreSQL, MinIO)

$ErrorActionPreference = "Stop"

Write-Host "🚀 Starting 360IQ UAT Environment..." -ForegroundColor Green
Write-Host "================================================" -ForegroundColor Cyan

# Check if docker is installed
try {
    $dockerVersion = docker --version
    Write-Host "✅ Docker found: $dockerVersion" -ForegroundColor Green
} catch {
    Write-Host "❌ Docker is not installed. Please install Docker first." -ForegroundColor Red
    exit 1
}

# Create docker directory if it doesn't exist
if (-not (Test-Path "docker")) {
    New-Item -ItemType Directory -Path "docker" -Force | Out-Null
}

# Create .env.uat if it doesn't exist
if (-not (Test-Path ".env.uat")) {
    Write-Host "⚠️  Creating .env.uat file..." -ForegroundColor Yellow
    $envContent = @"
DB_PASSWORD=your_uat_secure_password_here
MINIO_ACCESS_KEY=uatadmin
MINIO_SECRET_KEY=uatadmin123
JWT_SECRET=generate_with_openssl_rand_base64_32_here
SMTP_HOST=smtp.gmail.com
SMTP_PORT=587
SMTP_USERNAME=your_email@gmail.com
SMTP_PASSWORD=your_app_password
SMTP_FROM_EMAIL=noreply@uat.360iq.local
"@
    Set-Content -Path ".env.uat" -Value $envContent
}

# Create init-meta.sql if it doesn't exist
if (-not (Test-Path "docker/init-meta.sql")) {
    Write-Host "📝 Creating database initialization script..." -ForegroundColor Yellow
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
Write-Host "🐳 Building Docker images (this may take a few minutes)..." -ForegroundColor Cyan
docker-compose -f docker-compose.uat.yml build
if ($LASTEXITCODE -ne 0) {
    Write-Host "❌ Failed to build Docker images" -ForegroundColor Red
    exit 1
}

# Start services
Write-Host "✅ Starting UAT services..." -ForegroundColor Green
docker-compose -f docker-compose.uat.yml --env-file .env.uat up -d

Write-Host ""
Write-Host "================================================" -ForegroundColor Cyan
Write-Host "✨ 360IQ UAT Environment Started!" -ForegroundColor Green
Write-Host "================================================" -ForegroundColor Cyan
Write-Host ""

Write-Host "🔗 UAT ENDPOINTS:" -ForegroundColor Yellow
Write-Host "   Frontend:      http://localhost:3081" -ForegroundColor White
Write-Host "   Backend:       http://localhost:8093/api/v1" -ForegroundColor White
Write-Host "   MinIO (API):   http://localhost:9081" -ForegroundColor White
Write-Host "   MinIO (Web):   http://localhost:9171" -ForegroundColor White
Write-Host "   PostgreSQL:    localhost:5481" -ForegroundColor White
Write-Host ""

Write-Host "📋 USEFUL COMMANDS:" -ForegroundColor Yellow
Write-Host "   View logs:       docker-compose -f docker-compose.uat.yml logs -f" -ForegroundColor White
Write-Host "   View backend:    docker-compose -f docker-compose.uat.yml logs -f backend-uat" -ForegroundColor White
Write-Host "   Stop services:   docker-compose -f docker-compose.uat.yml down" -ForegroundColor White
Write-Host "   Restart:         docker-compose -f docker-compose.uat.yml restart" -ForegroundColor White
Write-Host ""

Write-Host "🎯 NEXT STEPS:" -ForegroundColor Yellow
Write-Host "   1. Wait 10 seconds for services to fully initialize" -ForegroundColor White
Write-Host "   2. Visit http://localhost:3081 in your browser" -ForegroundColor White
Write-Host "   3. Create a new tenant via API" -ForegroundColor White
Write-Host ""

Write-Host "⏳ Waiting for backend to be ready..." -ForegroundColor Cyan

$maxAttempts = 30
$attempt = 0

do {
    try {
        $response = Invoke-WebRequest -Uri "http://localhost:8093/api/v1/health" `
            -Headers @{"X-Tenant-ID" = "360iq_meta"} `
            -ErrorAction Stop
        Write-Host "✅ Backend is ready!" -ForegroundColor Green
        break
    } catch {
        $attempt++
        if ($attempt -le $maxAttempts) {
            Write-Host "   Attempt $attempt/$maxAttempts..." -ForegroundColor Gray
            Start-Sleep -Seconds 1
        } else {
            Write-Host "❌ Backend did not become ready in time" -ForegroundColor Red
            break
        }
    }
} while ($attempt -lt $maxAttempts)

Write-Host ""
docker-compose -f docker-compose.uat.yml ps

Write-Host ""
Write-Host "✨ Ready to go! Open http://localhost:3081 in your browser" -ForegroundColor Green
