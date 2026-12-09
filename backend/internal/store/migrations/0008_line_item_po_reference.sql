-- The purchase order a single material row belongs to, when the row itself prints one.
--
-- A supplier may issue one invoice that covers several purchase orders, with an order number on
-- each row. The header has room for only one purchase order number, so without this the others
-- were lost and the whole invoice was counted against one order. Empty means the row prints no
-- order number of its own (the usual case). Never guessed: it is only what the row says, or what
-- a person typed.
ALTER TABLE line_items ADD COLUMN po_reference text NOT NULL DEFAULT '';
