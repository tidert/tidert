package server

type voiceWords struct {
	unavailable, closing, disclosure, recording, caller, agent, whisper, unanswered string
	tags                                                                            []string
	followTitle, followBody                                                         string
	onLine, testCall, minutes, seconds                                              string
}

var voiceLanguages = map[string]voiceWords{
	"es": {
		unavailable: "Este número no está disponible en este momento. Por favor, vuelva a llamar más tarde.",
		closing:     "Lo siento, tengo que terminar esta llamada. Por favor, vuelva a llamar un poco más tarde. Adiós.",
		disclosure:  "Está hablando con un asistente virtual.", recording: "Esta llamada está siendo grabada.",
		caller: "Llamante", agent: "Agente",
		whisper:     "Llamada transferida por {agent}: {summary}",
		unanswered:  "La persona que ha pedido no está disponible en este momento. Le devolverá la llamada muy pronto. Adiós.",
		tags:        []string{"cliente potencial", "cliente", "pide que le llamen", "soporte", "cita", "proveedor", "impago", "spam", "otro"},
		followTitle: "Seguimiento de la llamada de {caller}",
		followBody:  "Acaba de terminar una llamada ({caller}, {duration}).\n\n1. Lee la transcripción de abajo.\n2. Registra la solicitud donde el equipo sigue las peticiones de los clientes.\n3. Haz lo que se prometió al llamante o prepáralo para validación, y avisa al responsable si es urgente o delicado.\n\nTranscripción:\n{transcript}",
		onLine:      "en el ", testCall: "una llamada de prueba", minutes: "min", seconds: "s",
	},
	"de": {
		unavailable: "Diese Nummer ist gerade nicht erreichbar. Bitte rufen Sie später noch einmal an.",
		closing:     "Es tut mir leid, ich muss dieses Gespräch jetzt beenden. Bitte rufen Sie etwas später noch einmal an. Auf Wiederhören.",
		disclosure:  "Sie sprechen mit einem virtuellen Assistenten.", recording: "Dieses Gespräch wird aufgezeichnet.",
		caller: "Anrufer", agent: "Agent",
		whisper:     "Anruf weitergeleitet von {agent}: {summary}",
		unanswered:  "Die gewünschte Person ist gerade nicht erreichbar. Sie ruft Sie sehr bald zurück. Auf Wiederhören.",
		tags:        []string{"Interessent", "Kunde", "Rückruf gewünscht", "Support", "Termin", "Lieferant", "Zahlungsrückstand", "Spam", "Sonstiges"},
		followTitle: "Nachbereitung des Anrufs von {caller}",
		followBody:  "Ein Anruf ist gerade zu Ende gegangen ({caller}, {duration}).\n\n1. Lies das Transkript unten.\n2. Erfasse das Anliegen dort, wo das Team Kundenanfragen verfolgt.\n3. Erledige, was dem Anrufer versprochen wurde, oder bereite es zur Freigabe vor, und informiere die Leitung, wenn es dringend oder heikel ist.\n\nTranskript:\n{transcript}",
		onLine:      "unter ", testCall: "einen Testanruf", minutes: "Min.", seconds: "Sek.",
	},
	"it": {
		unavailable: "Questo numero non è al momento disponibile. La preghiamo di richiamare più tardi.",
		closing:     "Mi dispiace, devo chiudere questa chiamata. La preghiamo di richiamare un po' più tardi. Arrivederci.",
		disclosure:  "Sta parlando con un assistente virtuale.", recording: "Questa chiamata è registrata.",
		caller: "Chiamante", agent: "Agente",
		whisper:     "Chiamata trasferita da {agent}: {summary}",
		unanswered:  "La persona richiesta non è al momento disponibile. La richiamerà molto presto. Arrivederci.",
		tags:        []string{"potenziale cliente", "cliente", "richiamata richiesta", "assistenza", "appuntamento", "fornitore", "insoluto", "spam", "altro"},
		followTitle: "Seguito della chiamata di {caller}",
		followBody:  "Una chiamata è appena terminata ({caller}, {duration}).\n\n1. Leggi la trascrizione qui sotto.\n2. Registra la richiesta dove il team segue le richieste dei clienti.\n3. Fai ciò che è stato promesso al chiamante o preparalo per la convalida, e avvisa il responsabile se è urgente o delicato.\n\nTrascrizione:\n{transcript}",
		onLine:      "al ", testCall: "una chiamata di prova", minutes: "min", seconds: "s",
	},
	"pt": {
		unavailable: "Este número não está disponível neste momento. Por favor, ligue mais tarde.",
		closing:     "Lamento, tenho de terminar esta chamada. Por favor, ligue um pouco mais tarde. Adeus.",
		disclosure:  "Está a falar com um assistente virtual.", recording: "Esta chamada está a ser gravada.",
		caller: "Chamador", agent: "Agente",
		whisper:     "Chamada transferida por {agent}: {summary}",
		unanswered:  "A pessoa que pediu não está disponível neste momento. Vai ligar-lhe de volta muito em breve. Adeus.",
		tags:        []string{"potencial cliente", "cliente", "pede contacto", "apoio", "marcação", "fornecedor", "pagamento em atraso", "spam", "outro"},
		followTitle: "Seguimento da chamada de {caller}",
		followBody:  "Uma chamada acabou de terminar ({caller}, {duration}).\n\n1. Lê a transcrição abaixo.\n2. Regista o pedido onde a equipa acompanha os pedidos dos clientes.\n3. Faz o que foi prometido ao chamador ou prepara-o para validação, e avisa o responsável se for urgente ou sensível.\n\nTranscrição:\n{transcript}",
		onLine:      "no ", testCall: "uma chamada de teste", minutes: "min", seconds: "s",
	},
	"ru": {
		unavailable: "Этот номер сейчас недоступен. Пожалуйста, перезвоните позже.",
		closing:     "Извините, мне нужно завершить звонок. Пожалуйста, перезвоните чуть позже. До свидания.",
		disclosure:  "Вы разговариваете с виртуальным ассистентом.", recording: "Этот звонок записывается.",
		caller: "Звонящий", agent: "Агент",
		whisper:     "Звонок переведён агентом {agent}: {summary}",
		unanswered:  "Нужный вам человек сейчас недоступен. Вам перезвонят очень скоро. До свидания.",
		tags:        []string{"потенциальный клиент", "клиент", "просит перезвонить", "поддержка", "встреча", "поставщик", "неоплата", "спам", "другое"},
		followTitle: "Обработка звонка от {caller}",
		followBody:  "Только что завершился звонок ({caller}, {duration}).\n\n1. Прочитай расшифровку ниже.\n2. Запиши запрос там, где команда ведёт обращения клиентов.\n3. Сделай то, что обещали звонящему, или подготовь это на согласование, и предупреди руководителя, если это срочно или деликатно.\n\nРасшифровка:\n{transcript}",
		onLine:      "на номер ", testCall: "тестовый звонок", minutes: "мин", seconds: "с",
	},
	"ja": {
		unavailable: "この番号は現在ご利用いただけません。後ほどおかけ直しください。",
		closing:     "申し訳ありませんが、通話を終了いたします。少し時間をおいておかけ直しください。失礼いたします。",
		disclosure:  "バーチャルアシスタントが対応しています。", recording: "この通話は録音されています。",
		caller: "発信者", agent: "エージェント",
		whisper:     "{agent}からの転送です：{summary}",
		unanswered:  "ご指名の担当者は現在対応できません。折り返しご連絡いたします。失礼いたします。",
		tags:        []string{"見込み客", "顧客", "折り返し希望", "サポート", "予約", "仕入先", "未払い", "迷惑電話", "その他"},
		followTitle: "{caller}からの電話の対応",
		followBody:  "通話が終了しました（{caller}、{duration}）。\n\n1. 下の文字起こしを読んでください。\n2. チームが顧客の依頼を管理している場所に記録してください。\n3. 発信者に約束したことを実行するか承認用に準備し、緊急または慎重を要する場合は責任者に知らせてください。\n\n文字起こし：\n{transcript}",
		onLine:      "", testCall: "テスト通話", minutes: "分", seconds: "秒",
	},
	"ko": {
		unavailable: "이 번호는 지금 연결할 수 없습니다. 잠시 후 다시 걸어 주세요.",
		closing:     "죄송하지만 통화를 종료해야 합니다. 잠시 후 다시 걸어 주세요. 안녕히 계세요.",
		disclosure:  "가상 비서와 통화 중입니다.", recording: "이 통화는 녹음됩니다.",
		caller: "발신자", agent: "에이전트",
		whisper:     "{agent}이(가) 연결한 통화입니다: {summary}",
		unanswered:  "찾으시는 분은 지금 통화할 수 없습니다. 곧 다시 연락드리겠습니다. 안녕히 계세요.",
		tags:        []string{"잠재 고객", "고객", "회신 요청", "지원", "예약", "공급업체", "미납", "스팸", "기타"},
		followTitle: "{caller} 통화 후속 조치",
		followBody:  "통화가 방금 끝났습니다 ({caller}, {duration}).\n\n1. 아래 녹취록을 읽으세요.\n2. 팀이 고객 요청을 관리하는 곳에 요청을 기록하세요.\n3. 발신자에게 약속한 일을 하거나 승인을 위해 준비하고, 긴급하거나 민감하면 책임자에게 알리세요.\n\n녹취록:\n{transcript}",
		onLine:      "", testCall: "테스트 통화", minutes: "분", seconds: "초",
	},
	"zh": {
		unavailable: "该号码暂时无法接通，请稍后再拨。",
		closing:     "抱歉，我需要结束这通电话，请稍后再拨。再见。",
		disclosure:  "您正在与虚拟助理通话。", recording: "本次通话将被录音。",
		caller: "来电人", agent: "智能体",
		whisper:     "{agent} 转接的来电：{summary}",
		unanswered:  "您要找的人暂时无法接听，稍后会尽快回电。再见。",
		tags:        []string{"潜在客户", "客户", "要求回电", "售后", "预约", "供应商", "欠款", "骚扰电话", "其他"},
		followTitle: "跟进 {caller} 的来电",
		followBody:  "一通电话刚刚结束（{caller}，{duration}）。\n\n1. 阅读下面的通话记录。\n2. 在团队跟进客户请求的地方记录该请求。\n3. 完成对来电人的承诺或准备好待审批，如紧急或敏感请通知负责人。\n\n通话记录：\n{transcript}",
		onLine:      "", testCall: "测试通话", minutes: "分", seconds: "秒",
	},
	"ar": {
		unavailable: "هذا الرقم غير متاح حاليًا. يُرجى معاودة الاتصال لاحقًا.",
		closing:     "عذرًا، يجب أن أنهي هذه المكالمة الآن. يُرجى معاودة الاتصال بعد قليل. مع السلامة.",
		disclosure:  "أنت تتحدث مع مساعد افتراضي.", recording: "هذه المكالمة مسجَّلة.",
		caller: "المتصل", agent: "الوكيل",
		whisper:     "مكالمة محوَّلة من {agent}: {summary}",
		unanswered:  "الشخص الذي طلبته غير متاح حاليًا. سيعاود الاتصال بك قريبًا جدًا. مع السلامة.",
		tags:        []string{"عميل محتمل", "عميل", "طلب معاودة اتصال", "دعم", "موعد", "مورّد", "مستحقات غير مدفوعة", "مزعج", "أخرى"},
		followTitle: "متابعة مكالمة {caller}",
		followBody:  "انتهت مكالمة للتو ({caller}، {duration}).\n\n1. اقرأ النص أدناه.\n2. سجّل الطلب حيث يتابع الفريق طلبات العملاء.\n3. نفّذ ما وُعد به المتصل أو جهّزه للموافقة، ونبّه المسؤول إذا كان الأمر عاجلًا أو حساسًا.\n\nالنص:\n{transcript}",
		onLine:      "على ", testCall: "مكالمة تجريبية", minutes: "د", seconds: "ث",
	},
}

func init() {
	en := voiceSettingsExamples["en"]
	for lang, w := range voiceLanguages {
		voiceSettingsExamples[lang] = voiceSettings{
			Instructions: en.Instructions,
			Unavailable:  w.unavailable,
			Closing:      w.closing,
			Disclosure:   w.disclosure,
			Recording:    w.recording,
			CallerLabel:  w.caller,
			AgentLabel:   w.agent,
			Whisper:      w.whisper,
			Unanswered:   w.unanswered,
			Report:       &callReportSpec{Channel: "email", Tags: w.tags},
			AfterCall:    &afterCallSpec{Action: "task", Title: w.followTitle, Body: w.followBody},
		}
	}
}
