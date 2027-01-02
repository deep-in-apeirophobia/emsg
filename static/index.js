// The largest message the server accepts: MaxMessageBytes in
// handlers/socket/client.go.
const maxMessageBytes = 32 * 1024;

// The app's root, which is not "/" when a proxy serves it under a prefix.
const appRoot = new URL(window.chatdata.base, location.href);

var sock,
	pingTimer,
	retryDelay = 300,
	pingSentAt = 0; // 0 when no reply is pending

// Browsers only allow notifications on https and localhost. On plain http the
// API is missing or always refuses, and the chat works without it.
if (window.isSecureContext && "Notification" in window) {
	try {
		Notification.requestPermission();
	} catch (e) {
		console.log("Notifications are not available");
	}
}

const msgcnt = document.getElementById("messages");

const encModal = document.getElementById("encKeyDia");
const encInput = encModal.querySelector("input")
const encMessage = encModal.querySelector("#message")

var encryptionKey = ""

const go = new Go()

function updateEncryptionKey(newkey) {
	encryptionKey = newkey;

	const failedmessages = msgcnt.querySelectorAll("span[data-encfailed]")
	if (!failedmessages.length) return;

	loadEncryptionModule().then(() => {
		for (let msg of failedmessages) {
			const res = AESDecrypt(msg.dataset.encval, encryptionKey)
			if (res.error) {
				msg.innerText = res.error;
				msg.dataset.encfailed = true;
			} else {
				delete msg.dataset.encfailed;
				msg.innerText = res.result;
			}
		}
	}).catch(console.error)
}

// Opened from here and not with a "command" attribute, which only works in
// browsers from 2025 on.
function openEncryptionDialog(message) {
	encMessage.innerText = message || "";
	if (!encModal.open) encModal.showModal();
}
document.getElementById("encKeyBtn").addEventListener("click", () => openEncryptionDialog());
document.getElementById("cancelBtn").addEventListener("click", () => encModal.close("cancel"));

encModal.addEventListener("close", (e) => {
	if (encModal.returnValue == "cancel")
		return
	if (encModal.returnValue)
		updateEncryptionKey(encInput.value)
	encModal.returnValue = ""
})

const userColors = [
	"text-blue-400",
	"text-gray-400",
	"text-sky-400",
	"text-rose-400",
	"text-yellow-400",
	"text-violet-400",
	"text-pink-400",
	"text-purple-400",
	"text-green-400",
	"text-lime-400",
	"text-brown-400",
];

function getUserColor(id) {
	let val = 0;

	for (let ch in id) {
		val = val * 713 + Number(id.charCodeAt(ch));
	}
	return userColors[val % userColors.length];
}

function handleJoinMessage(msg) {
	const newmsg = document.createElement("div");
	newmsg.classList.add("text-center", "text-gray-400", "text-sm", "p-1");
	newmsg.innerText = msg.message;
	msgcnt.appendChild(newmsg);

	if (msg.user_id !== window.chatdata.user_id) {
		try {
			const notif = new Notification(
				`${msg.username} (${msg.user_id.slice(0, 5)}) joined the room`,
			);
		} catch (e) {
			console.log("Failed to create notification");
		}
	}
}
function handleLeaveMessage(msg) {
	const newmsg = document.createElement("div");
	newmsg.classList.add("text-center", "text-red-400", "text-sm", "p-1");
	newmsg.innerText = msg.message;
	msgcnt.appendChild(newmsg);

	if (msg.user_id !== window.chatdata.user_id) {
		try {
			const notif = new Notification(
				`${msg.username} (${msg.user_id.slice(0, 5)}) left the room`,
			);
		} catch (e) {
			console.log("Failed to create notification");
		}
	}
}

async function handleUserMessage(msg) {
	const newmsg = document.createElement("div");
	newmsg.classList.add("text-base", "text-white", "p-1");

	if (msg.user_id === window.chatdata.user_id) {
		newmsg.classList.add(
			"hover:bg-blue-600/20",
			"bg-blue-600/10",
			"rounded-md",
			"bg-clip-padding",
			"backdrop-filter",
			"backdrop-blur-2xl",
			"bg-opacity-10",
		);
	} else {
		newmsg.classList.add("hover:bg-slate-800");
	}

	const color = getUserColor(msg.user_id);
	const username = document.createElement("span");
	username.classList.add("text-base", "font-semibold", color);
	username.innerText = msg.username;
	newmsg.appendChild(username);

	const userid = document.createElement("span");
	userid.classList.add("text-base", color);
	userid.innerText = ` (${msg.user_id.slice(0, 5)}): `;
	newmsg.appendChild(userid);

	const msgtext = document.createElement("span");
	msgtext.classList.add("message")
	if (msg.type === "ENCRYPTED_MESSAGE") {
		msgtext.dataset.encval = msg.message;
		const res = await loadEncryptionModule().then(
			() => AESDecrypt(msg.message, encryptionKey),
			() => ({ error: "Could not load the encryption module, check the connection" }),
		)
		if (res.error) {
			msgtext.innerText = res.error;
			msgtext.dataset.encfailed = true;
			openEncryptionDialog("Decryption failed: " + res.error)
		} else
			msgtext.innerText = res.result;
	} else {
		// The server has already escaped the HTML.
		msgtext.innerHTML = msg.message;
	}
	newmsg.appendChild(msgtext);

	msgcnt.appendChild(newmsg);
	newmsg.scrollIntoView({
		behavior: "smooth",
	});

	if (msg.user_id !== window.chatdata.user_id) {
		try {
			const notif = new Notification(
				`New message from ${msg.username} (${msg.user_id.slice(0, 5)})`,
			);
		} catch (e) {
			console.log("Failed to create notification");
		}
	}
}

function showMessage(msg) {
	if (msg.type === "JOINED") {
		return handleJoinMessage(msg);
	} else if (msg.type === "LEFT") {
		return handleLeaveMessage(msg);
	} else if (msg.type === "TEXT_MESSAGE") {
		return handleUserMessage(msg);
	} else if (msg.type === "ENCRYPTED_MESSAGE") {
		return handleUserMessage(msg);
	}
}

// Loading the encryption module takes a moment. Showing one message at a time
// keeps them in order.
var messageQueue = Promise.resolve();

function handleMessage(e) {
	const msg = JSON.parse(e.data);

	if (msg.type === "PONG") {
		pingSentAt = 0;
		return;
	}
	messageQueue = messageQueue.then(() => showMessage(msg)).catch(console.error);
}

function setStatus(content) {
	const status = document.getElementById("conn-stat");
	status.replaceChildren(content);
	status.classList.toggle("hidden", !content);
}

// A slow line can take many seconds to answer. Reconnecting loses the messages
// sent in between, so only give up when the line looks dead.
const pongDeadline = 30000;

function pingInterval(interval = 5000) {
	if (!pingSentAt) {
		pingSentAt = Date.now();
		sock.send(
			JSON.stringify({
				type: "PING",
			}),
		);
	} else if (Date.now() - pingSentAt > pongDeadline) {
		sock.close();
		return;
	}
	pingTimer = setTimeout(() => pingInterval(interval), interval);
}

// A restarted server may not know this login any more. Offer a link instead of
// reloading, which would clear the messages on screen.
async function isLoggedOut() {
	const deadline = new AbortController();
	const timer = setTimeout(() => deadline.abort(), 5000);
	try {
		const res = await fetch(location.href, { redirect: "manual", signal: deadline.signal });
		return res.type === "opaqueredirect";
	} catch (e) {
		return false; // no connection, keep trying
	} finally {
		clearTimeout(timer);
	}
}

function init() {
	// Older browsers need the full ws:// address.
	const url = new URL("ws/" + encodeURIComponent(window.chatdata.room_id), appRoot);
	url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
	sock = new WebSocket(url.href);
	let opened = false;

	sock.addEventListener("open", function() {
		opened = true;
		pingSentAt = 0;
		setStatus("");
		pingInterval();
	});

	sock.addEventListener("close", async function(e) {
		clearTimeout(pingTimer);
		// The server gives a reason when it is full or this client is too slow.
		setStatus(e.reason ? `Disconnected: ${e.reason}` : "Connecting...");
		retryDelay = opened && !e.reason ? 300 : Math.min(retryDelay * 2, 10000);

		if (!opened && await isLoggedOut()) {
			const link = document.createElement("a");
			link.href = location.href;
			link.className = "underline";
			link.innerText = "The server logged you out. Log in again";
			setStatus(link);
			return;
		}
		setTimeout(init, retryDelay);
	});
	sock.addEventListener("message", handleMessage);
}

async function handleSubmit(e) {
	e.preventDefault();
	const input = document.getElementById("msgbox");
	const text = input.value;
	const msg = {
		message: text,
		type: "TEXT_MESSAGE",
	};

	if (encryptionKey) {
		const connected = () => sock && sock.readyState === WebSocket.OPEN;
		try {
			if (!encryptionLoaded && connected()) setStatus("Loading encryption, your message is waiting...");
			await loadEncryptionModule();
			if (connected()) setStatus("");
		} catch (err) {
			if (connected()) setStatus("");
			alert("Not sent: the encryption module did not load. Check the connection and try again.");
			return;
		}
		const result = AESEncrypt(text, encryptionKey)
		if (!result.result) {
			alert("Not sent: " + result.error);
			return;
		}
		msg.message = result.result;
		msg.type = "ENCRYPTED_MESSAGE";
	}

	const data = JSON.stringify(msg);
	if (new TextEncoder().encode(data).length > maxMessageBytes) {
		alert("This message is too long. Send it in smaller parts.");
		return;
	}
	// Without a connection, keep the text in the box.
	if (!sock || sock.readyState !== WebSocket.OPEN) return;
	sock.send(data);

	// Someone may have typed on while the encryption module was loading.
	if (input.value === text) input.value = "";
}

function handleKeyPressEvent(e) {
	const input = document.getElementById("msgbox");
	if (e.key === "Enter") {
		if (e.metaKey || e.ctrlKey) {
			e.preventDefault();
			const start = input.selectionStart;
			const end = input.selectionEnd;

			input.value =
				input.value.substring(0, start) + "\n" + input.value.substring(end);

			input.selectionStart = input.selectionEnd = start + 1;
		} else {
			// handleSubmit(e);
			document.getElementById("msgform").requestSubmit();
			e.preventDefault();
		}
	}
}


var encryptionModule = null;
var encryptionLoaded = false;

// Loads the module once. After a failed download, the next call tries again.
function loadEncryptionModule() {
	if (!encryptionModule) {
		encryptionModule = fetch(new URL("static/kasenc.wasm", appRoot))
			.then(res => {
				if (!res.ok) throw new Error("HTTP " + res.status);
				return res.arrayBuffer();
			})
			.then(bytes => WebAssembly.instantiate(bytes, go.importObject))
			.then(result => {
				go.run(result.instance);
				encryptionLoaded = true;
			});
		encryptionModule.catch(() => { encryptionModule = null; });
	}
	return encryptionModule;
}
loadEncryptionModule().catch(console.error)

init();
