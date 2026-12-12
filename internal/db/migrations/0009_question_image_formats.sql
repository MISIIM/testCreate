-- Question-image uploads are stored as lossless PNG or high-quality JPEG.
ALTER TABLE files DROP CONSTRAINT IF EXISTS files_mime_check;
ALTER TABLE files ADD CONSTRAINT files_mime_check CHECK (mime IN ('image/webp','image/png','image/jpeg'));
