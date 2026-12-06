package tts

// Voice is an English Kokoro voice users can pick.
type Voice struct {
	ID    string
	Label string
}

// DefaultVoice is used until a member picks one. Fenrir speaks with "Fenrir".
const DefaultVoice = "am_fenrir"

// Voices lists the Kokoro v1.0 English voices offered in /tts voice (Discord allows up to 25 choices).
var Voices = []Voice{
	{"am_fenrir", "Fenrir · US male"},
	{"am_michael", "Michael · US male"},
	{"am_puck", "Puck · US male"},
	{"am_adam", "Adam · US male"},
	{"af_heart", "Heart · US female"},
	{"af_bella", "Bella · US female"},
	{"af_nicole", "Nicole · US female"},
	{"af_sarah", "Sarah · US female"},
	{"af_sky", "Sky · US female"},
	{"af_nova", "Nova · US female"},
	{"bm_george", "George · UK male"},
	{"bm_fable", "Fable · UK male"},
	{"bm_lewis", "Lewis · UK male"},
	{"bf_emma", "Emma · UK female"},
	{"bf_isabella", "Isabella · UK female"},
}

func voiceLabel(id string) string {
	for _, v := range Voices {
		if v.ID == id {
			return v.Label
		}
	}
	return id
}

func validVoice(id string) bool {
	for _, v := range Voices {
		if v.ID == id {
			return true
		}
	}
	return false
}
