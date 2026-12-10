FROM busybox:1.37 AS build
WORKDIR /app
COPY package.txt ./
RUN cat package.txt > deps.txt
COPY . .
RUN wc -l src/app.sh > size.txt

FROM busybox:1.37
COPY --from=build /app/size.txt /size.txt
CMD ["cat", "/size.txt"]
