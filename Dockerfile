FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /service .

FROM scratch
COPY --from=build /service /service
USER 65532:65532
EXPOSE 8080 6060
ENTRYPOINT ["/service"]
