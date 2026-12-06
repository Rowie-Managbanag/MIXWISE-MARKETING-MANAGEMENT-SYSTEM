FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /mixwise-server ./cmd/server

FROM alpine:3.20
RUN addgroup -S mixwise && adduser -S mixwise -G mixwise
COPY --from=build /mixwise-server /mixwise-server
USER mixwise
EXPOSE 8080
ENTRYPOINT ["/mixwise-server"]
