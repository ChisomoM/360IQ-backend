#!/usr/bin/env pwsh

# 360IQ Alternative Development Environment Startup Script
# This script starts all alternative development services on different ports
# Useful for running multiple dev environments simultaneously

$ErrorActionPreference = "Stop"

Write-Host "🔄 Starting 360IQ Alternative Development Environment..." -ForegroundColor Green
Write-Host "============================================================" -ForegroundColor Cyan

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

# Create .env.alt-dev if it doesn't exist
if (-not (Test-Path ".env.alt-dev")) {
    Write-Host "⚠️  Creating .env.alt-dev file..." -ForegroundColor Yellow

$envContent = @"
DB_PASSWORD=alt_360iq_dev_pass_67890
MINIO_ACCESS_KEY=altadmin
MINIO_SECRET_KEY=altadmin123
JWT_SECRET=alt_dev_jwt_secret_67890_change_me_to_random_string
SMTP_HOST=smtp.gmail.com
SMTP_PORT=587
SMTP_USERNAME=your_email@gmail.com
SMTP_PASSWORD=your_app_password
SMTP_FROM_EMAIL=noreply@alt.360iq.dev
"@

    Set-Content -Path ".env.alt-dev" -Value $envContent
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
docker-compose -f docker-compose.alt-dev.yml build

if ($LASTEXITCODE -ne 0) {
    Write-Host "❌ Failed to build Docker images" -ForegroundColor Red
    exit 1
}

# Start services
Write-Host "✅ Starting alternative development services..." -ForegroundColor Green
docker-compose -f docker-compose.alt-dev.yml --env-file .env.alt-dev up -d

Write-Host ""
Write-Host "============================================================" -ForegroundColor Cyan
Write-Host "🎯 360IQ Alternative Development Environment Started!" -ForegroundColor Green
Write-Host "============================================================" -ForegroundColor Cyan
Write-Host ""

Write-Host "🔗 ALTERNATIVE DEV ENDPOINTS:" -ForegroundColor Yellow
Write-Host "   Frontend:      http://localhost:3173" -ForegroundColor White
Write-Host "   Backend:       http://localhost:8191/api/v1" -ForegroundColor White
Write-Host "   MinIO (API):   http://localhost:9171" -ForegroundColor White
Write-Host "   MinIO (Web):   http://localhost:9261 (altadmin / altadmin123)" -ForegroundColor White
Write-Host "   PostgreSQL:    localhost:5573 (360iq_user / alt_360iq_dev_pass_67890)" -ForegroundColor White
Write-Host ""

Write-Host "📋 USEFUL COMMANDS:" -ForegroundColor Yellow
Write-Host "   View logs:     docker-compose -f docker-compose.alt-dev.yml logs -f" -ForegroundColor White
Write-Host "   Backend logs:  docker-compose -f docker-compose.alt-dev.yml logs -f backend-alt-dev" -ForegroundColor White
Write-Host "   Stop services: docker-compose -f docker-compose.alt-dev.yml down" -ForegroundColor White
Write-Host "   Restart:       docker-compose -f docker-compose.alt-dev.yml restart" -ForegroundColor White
Write-Host ""

Write-Host "ℹ️  NOTE: This environment runs on different ports than the main dev environment" -ForegroundColor Cyan
Write-Host "   to allow running multiple development environments simultaneously." -ForegroundColor Cyan
Write-Host ""