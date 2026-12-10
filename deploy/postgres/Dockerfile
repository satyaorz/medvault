FROM postgres:17-alpine AS extension

RUN apk add --no-cache build-base git
WORKDIR /vector
RUN git clone --depth 1 --branch v1.0.0 https://github.com/pgvector/pgvector.git . \
    && make with_llvm=no OPTFLAGS="" \
    && make with_llvm=no DESTDIR=/extension install

# Keep the Alpine PostgreSQL base used by existing volume data.
FROM postgres:17-alpine

COPY --from=extension /extension/ /
