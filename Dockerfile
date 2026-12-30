FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /boxdbot .

FROM alpine:3
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 bot
COPY --from=build /boxdbot /usr/local/bin/boxdbot
USER bot
ENV GOMEMLIMIT=400MiB
CMD ["boxdbot"]
