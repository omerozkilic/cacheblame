FROM alpine
RUN echo hi
RUN ["npm","ci"]
RUN <<EOF
set -e
echo body
EOF
