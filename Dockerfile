# Stage: build
FROM rust:bookworm AS build

WORKDIR /app

# Cache dependencies first
COPY Cargo.toml Cargo.lock ./
RUN mkdir -p src && echo "fn main() {}" > src/main.rs && cargo build --release && rm -rf src

# Copy full source and embedded assets, then build release binary
COPY . .
RUN touch src/main.rs && cargo build --release

# Stage: prod
FROM debian:bookworm-slim AS prod

RUN apt-get update && apt-get install -y --no-install-recommends \
    ffmpeg \
    ca-certificates \
    tzdata \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY --from=build /app/target/release/neo ./neo
COPY --from=build /app/games ./games

CMD ["./neo"]
