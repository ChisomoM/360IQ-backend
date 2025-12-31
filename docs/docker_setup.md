# Docker Setup Guide

## Requirements
- Docker Desktop / Docker Engine installed.
- Docker Compose.

## Running Locally

1. **Build and Run**:
   ```bash
   docker-compose up --build
   ```
   This will:
   - Build the Go backend container.
   - Start a PostgreSQL 15 container.
   - Wait for Postgres to be healthy before starting the backend.
   - Seed the database (if in `development` mode and empty).

2. **Stopping**:
   ```bash
   docker-compose down
   ```
   To remove volumes (reset DB):
   ```bash
   docker-compose down -v
   ```

## Troubleshooting

- **Database Connection Failed**: Ensure the `postgres` service is healthy. Docker Compose handles this with `depends_on: condition: service_healthy`.
- **Seeding Issues**: Seeding only runs if the DB tables are empty. If you need to re-seed, run `docker-compose down -v` to wipe the volumes.
- **Ports**: Backend is exposed on `8032`, Postgres on `5432`. Ensure these ports are free on your host machine.
