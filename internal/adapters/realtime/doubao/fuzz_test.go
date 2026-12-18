package doubao

import "testing"

func FuzzParseServerEvent(f *testing.F) {
	f.Add([]byte(`{"type":"session.created","session":{"id":"dlg-1"}}`))
	f.Add([]byte(`{"type":"response.function_call_arguments.done","items":[{"call_id":"c1","name":"annotate_screen","arguments":"{}"}]}`))
	f.Add([]byte(`{"type":"error","error":{"code":52000042,"message":"idle"}}`))
	f.Add([]byte(`{`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		ev, err := parseServerEvent(raw)
		if err != nil {
			return
		}
		if ev.Error != nil {
			_, _ = mapSafeServerError(ev.Error)
		}
		for _, it := range ev.Items {
			_, _, _ = parseAnnotateScreenToolCall(it.Name, it.Arguments, turnAnnotationContext{
				SessionID:     "fuzz",
				Epoch:         1,
				TurnID:        "t1",
				ObservationID: "obs-1",
			})
		}
	})
}
