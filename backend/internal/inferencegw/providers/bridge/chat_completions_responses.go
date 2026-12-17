package bridge

import (
	"context"
	"io"

	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

// ResponsesViaChat uses the connector's selected Chat transport, including
// provider-specific model names and authentication.
func ResponsesViaChat(ctx context.Context, c chatTarget, p responses.ResponseNewParams) (*inferencegw.ResponsesResult, error) {
	if err := convert.CheckResponses(ctx, c.Name(), &p, false); err != nil {
		return nil, err
	}
	q, err := convert.ResponsesParamsToChatCompletionParams(p)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	r, err := c.ChatCompletion(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(r.Completion.Choices) == 0 {
		return nil, invalidReply(c.Name(), io.ErrUnexpectedEOF)
	}
	return &inferencegw.ResponsesResult{Response: convert.ChatCompletionToResponsesResponse(r.Completion, convert.ResponsesToolNames(p.Tools)), CacheCreationTokens: r.CacheCreationTokens}, nil
}

type responseEvent = inferencegw.ResponsesStreamResult

func ResponsesStreamViaChat(ctx context.Context, c chatTarget, p responses.ResponseNewParams) (<-chan responseEvent, error) {
	if err := convert.CheckResponses(ctx, c.Name(), &p, false); err != nil {
		return nil, err
	}
	q, err := convert.ResponsesParamsToChatCompletionParams(p)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	q.StreamOptions.IncludeUsage = openai.Bool(true)
	in, err := c.ChatCompletionStream(ctx, q)
	if err != nil {
		return nil, err
	}
	return relay(ctx, in, func(send func(responseEvent) error) error {
		state := convert.NewChatCompletionsStreamState(convert.ResponsesToolNames(p.Tools))
		for v := range in {
			if v.Err != nil {
				return v.Err
			}
			for _, ev := range convert.ChatCompletionChunkToResponsesEvents(*v.Chunk, state) {
				if err := send(responseEvent{Event: ev, CacheCreationTokens: v.CacheCreationTokens}); err != nil {
					return err
				}
				if ev.Type == "response.completed" || ev.Type == "response.incomplete" {
					return nil
				}
			}
		}
		// A clean finish may lack a trailing usage chunk.
		if ev := state.FlushPendingCompletion(0, 0, 0); ev != nil {
			return send(responseEvent{Event: *ev})
		}
		return invalidReply(c.Name(), io.ErrUnexpectedEOF)
	}, func(err error) responseEvent { return responseEvent{Err: err} }), nil
}
