-- The text of each page of each document, as read from the PDF.
--
-- Every value taken from a document later points at a page and the exact words it came from,
-- so a person can check it against the original. That needs the text kept per page.
CREATE TABLE document_pages (
    document_id uuid    NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
    page_number integer NOT NULL CHECK (page_number > 0),
    text        text    NOT NULL,
    PRIMARY KEY (document_id, page_number)
);
