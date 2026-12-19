-- migr:statement 1
CREATE TABLE "tickets" (
    "id" bigint GENERATED ALWAYS AS IDENTITY NOT NULL,
    "title" varchar(255) NOT NULL,
    PRIMARY KEY ("id")
);
