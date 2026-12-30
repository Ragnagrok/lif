# What build.sh leaves in out: the program, which has all it needs inside, and the portal.
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY out/ ./
ENV LISTEN=0.0.0.0
ENTRYPOINT ["/app/server"]
CMD ["serve", "8080"]
