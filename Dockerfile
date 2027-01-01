FROM golang:1.27

WORKDIR /shopping-list

COPY . ./

RUN go build -o /app .

CMD ["/app"]