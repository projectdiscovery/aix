FROM alpine:3.25.0
RUN apk -U upgrade --no-cache \
    && apk add --no-cache bind-tools ca-certificates

ARG TARGETPLATFORM
COPY $TARGETPLATFORM/aix /usr/local/bin/

ENTRYPOINT ["aix"]
