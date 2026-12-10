package server

type voiceTexts struct {
	closing, disclosure, recording string
}

var voiceLanguages = map[string]voiceTexts{
	"ar": {
		closing:    "عذرًا، يجب أن أنهي هذه المكالمة الآن. يُرجى معاودة الاتصال بعد قليل. مع السلامة.",
		disclosure: "أنت تتحدث مع مساعد افتراضي.",
		recording:  "هذه المكالمة مسجَّلة.",
	},
	"de": {
		closing:    "Es tut mir leid, ich muss dieses Gespräch jetzt beenden. Bitte rufen Sie etwas später noch einmal an. Auf Wiederhören.",
		disclosure: "Sie sprechen mit einem virtuellen Assistenten.",
		recording:  "Dieses Gespräch wird aufgezeichnet.",
	},
	"en": {
		closing:    "I'm sorry, I have to end this call now. Please call back a little later. Goodbye.",
		disclosure: "You are speaking with a virtual assistant.",
		recording:  "This call is recorded.",
	},
	"es": {
		closing:    "Lo siento, tengo que terminar esta llamada. Por favor, vuelva a llamar un poco más tarde. Adiós.",
		disclosure: "Está hablando con un asistente virtual.",
		recording:  "Esta llamada está siendo grabada.",
	},
	"fr": {
		closing:    "Je dois malheureusement mettre fin à cet appel. Merci de rappeler un peu plus tard, au revoir.",
		disclosure: "Vous parlez avec un assistant virtuel.",
		recording:  "Cet appel est enregistré.",
	},
	"it": {
		closing:    "Mi dispiace, devo chiudere questa chiamata. La preghiamo di richiamare un po' più tardi. Arrivederci.",
		disclosure: "Sta parlando con un assistente virtuale.",
		recording:  "Questa chiamata è registrata.",
	},
	"ja": {
		closing:    "申し訳ありませんが、通話を終了いたします。少し時間をおいておかけ直しください。失礼いたします。",
		disclosure: "バーチャルアシスタントが対応しています。",
		recording:  "この通話は録音されています。",
	},
	"ko": {
		closing:    "죄송하지만 통화를 종료해야 합니다. 잠시 후 다시 걸어 주세요. 안녕히 계세요.",
		disclosure: "가상 비서와 통화 중입니다.",
		recording:  "이 통화는 녹음됩니다.",
	},
	"pt": {
		closing:    "Lamento, tenho de terminar esta chamada. Por favor, ligue um pouco mais tarde. Adeus.",
		disclosure: "Está a falar com um assistente virtual.",
		recording:  "Esta chamada está a ser gravada.",
	},
	"ru": {
		closing:    "Извините, мне нужно завершить звонок. Пожалуйста, перезвоните чуть позже. До свидания.",
		disclosure: "Вы разговариваете с виртуальным ассистентом.",
		recording:  "Этот звонок записывается.",
	},
	"zh": {
		closing:    "抱歉，我需要结束这通电话，请稍后再拨。再见。",
		disclosure: "您正在与虚拟助理通话。",
		recording:  "本次通话将被录音。",
	},
}
