FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/peperate .

FROM alpine:3.23
RUN addgroup -S -g 10001 peperate \
    && adduser -S -D -H -u 10001 -G peperate peperate \
    && install -d -o peperate -g peperate /var/lib/peperate/private /var/lib/peperate/public
COPY --from=build /out/peperate /usr/local/bin/peperate
USER peperate
ENTRYPOINT ["/usr/local/bin/peperate"]
CMD ["serve"]
