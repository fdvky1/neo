# Stage: build
FROM golang:1.27-alpine AS build

# Install build dependencies (CGO for go-sqlite3 + govips)
RUN apk add --no-cache gcc musl-dev vips-dev git

WORKDIR /app

# Download dependencies first
COPY go.mod go.sum ./

RUN go mod edit -replace=go.mau.fi/whatsmeow=git.fdvky.me/Fd/whatsmeow@v0.0.0-20261219033752-44dd5b36af2f
RUN git config --global --add url."https://git.fdvky.me/".insteadOf "http://git.fdvky.me/"
RUN go env -w GOPRIVATE='git.fdvky.me/*'
RUN go env -w GONOPROXY='git.fdvky.me/*'
RUN go env -w GONOSUMDB='git.fdvky.me/*'

RUN go mod download

# Copy source code and build
COPY . .
RUN CGO_ENABLED=1 GOOS=linux go build -trimpath -ldflags="-w -s" -o /app/neo .

# Stage: prod
FROM alpine:3.24 AS prod

RUN apk add --no-cache \
    ffmpeg \
    vips \
    ca-certificates \
    tzdata

WORKDIR /app

# Copy the binary from the build stage
COPY --from=build /app/neo .
COPY --from=build /app/games .

# Command to run the application
CMD ["./neo"]
