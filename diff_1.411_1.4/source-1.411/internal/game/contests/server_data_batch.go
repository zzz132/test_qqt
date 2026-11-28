package contests

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	"fmt"
	"io"
)

const serverDataBatchRawLimit = 44 * 1024

type serverDataBatch struct {
	Compressed []byte `json:"batch_zlib"`
}

func encodeServerDataBatch(records []json.RawMessage) ([]byte, error) {
	raw, err := json.Marshal(records)
	if err != nil {
		return nil, err
	}
	if len(raw) > serverDataBatchRawLimit+maximumRecordBytes || len(records) > 128 {
		return nil, fmt.Errorf("event batch exceeds bounded input")
	}
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err = writer.Write(raw); err != nil {
		return nil, err
	}
	if err = writer.Close(); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(serverDataBatch{compressed.Bytes()})
	if err != nil || len(encoded) > maximumRecordBytes {
		return nil, fmt.Errorf("compressed event batch exceeds record limit")
	}
	return encoded, nil
}
func decodeServerDataBatch(encoded []byte) ([]json.RawMessage, error) {
	var batch serverDataBatch
	if json.Unmarshal(encoded, &batch) != nil || len(batch.Compressed) == 0 {
		return nil, fmt.Errorf("data event batch missing")
	}
	input := bytes.NewReader(batch.Compressed)
	reader, err := zlib.NewReader(input)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(reader, serverDataBatchRawLimit+maximumRecordBytes+1))
	closeErr := reader.Close()
	if err != nil || closeErr != nil || len(raw) > serverDataBatchRawLimit+maximumRecordBytes || input.Len() != 0 {
		return nil, fmt.Errorf("event batch compression bounds")
	}
	var records []json.RawMessage
	if json.Unmarshal(raw, &records) != nil || len(records) < 1 || len(records) > 128 {
		return nil, fmt.Errorf("event batch count/JSON invalid")
	}
	return records, nil
}
