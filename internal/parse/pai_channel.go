package parse

import "github.com/Anshuman115/heliolytics/internal/health"

const (
	paiChannelReply  = 0x0D
	paiChannelHeader = 3
	paiChannelOK     = 0
)

// parsePAIChannel decodes the reply to "0C since u32" on endpoint 0x0022:
// 0D, status, count, then versioned records. The count does not gate decoding
// and any status other than 0 yields no rows.
func parsePAIChannel(raw []byte, window Window) ([]health.PAIRecord, TypeResult, error) {
	if len(raw) < paiChannelHeader || raw[0] != paiChannelReply {
		return nil, TypeResult{}, newError(ErrCodeInvalidFraming, health.TypePAIChannel, 0,
			"PAI channel reply does not start with a 0D status count header")
	}
	if raw[1] != paiChannelOK {
		return nil, newResult(0, 0, nil), nil
	}
	records, unknownAt, err := decodePAIRecords(health.TypePAIChannel, raw, paiChannelHeader, window)
	if err != nil {
		return nil, TypeResult{}, err
	}
	return records, paiResult(records, unknownAt), nil
}
