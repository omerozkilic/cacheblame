ARG CB_TAG=9.9.9-sentinel
FROM busybox:1.37 AS base
WORKDIR /app
COPY a.txt ./
RUN cat a.txt > a.out

FROM busybox:${CB_TAG} AS deps
ENV TOKEN_HINT=c0ffee-sentinel
LABEL v=9.9.9-sentinel
WORKDIR /deps
COPY b.txt ./
RUN wc -c b.txt > b.out

FROM base AS final
ARG CB_ARG=synthetic-default
COPY --from=deps /deps/b.out ./
COPY c.txt ./
RUN echo "$CB_ARG" | wc -c > arg.len && cat c.txt
