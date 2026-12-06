# The image of the example content service. Build it from the root of the
# repository:
#
#   docker build -f examples/content-service/Dockerfile -t content-service:local .
#
# The final stage has no shell and no package manager, and it runs as the
# user nonroot. The Host reads the version of the git program when it
# starts, and the Git store runs git. Thus the image has the git program of
# the build stage and its libraries. It has the Git store and the SQLite
# store. The configuration, the context, the signing key, the issuer file
# and the credentials file come from mounted files. The store, the work
# directory and the publish directory are volumes. Each base image is
# pinned by digest.

FROM docker.io/library/golang:1.27.2-bookworm@sha256:5cf287a799e6b94384bad13d16b14904c531f51ba65792237e122ce42b392f61 AS build
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly
WORKDIR /src
COPY src/lifecycle-core/ src/lifecycle-core/
COPY src/cel-handoff/ src/cel-handoff/
COPY examples/content-service/ examples/content-service/
RUN cd src/cel-handoff && go build -trimpath -buildvcs=false -o /out/cel-handoff ./cmd/cel-handoff
RUN cd examples/content-service && go build -trimpath -buildvcs=false -tags entelos_sqlite -o /out/content-service .
# The git program and each library that it needs, except the C library of
# the final stage. The build stage and the final stage are Debian 12.
RUN mkdir -p /out/lib && ldd /usr/bin/git | awk '$2 == "=>" && $1 !~ /^libc[.]so/ {print $3}' | xargs -r cp -L -t /out/lib/ \
 && cp /usr/bin/git /out/git && /out/git --version

FROM gcr.io/distroless/base-debian12:nonroot@sha256:7f0c72cd138b442ae0deeb69c08b1acf5525439ba251a49ad93c320a061567e5
COPY --from=build /out/content-service /out/cel-handoff /opt/entelos/bin/
COPY --from=build /out/git /usr/bin/git
COPY --from=build /out/lib/ /usr/lib/
COPY src/protocol/schema/ /opt/entelos/protocol/schema/
COPY src/protocol/approval/schema/ /opt/entelos/protocol/approval/schema/
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/opt/entelos/bin/content-service"]
CMD ["--config", "/etc/content-service/config.json"]
