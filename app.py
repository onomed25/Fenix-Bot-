import os
os.environ["GRADIO_SSR_MODE"] = "False"
import spaces
import subprocess
import httpx
from fastapi import Request, Response
from fastapi.responses import HTMLResponse, StreamingResponse
from gradio import Server

bot_proc = None
BOT_PORT = "8038"


def start_bot():
    """Inicia o binário do bot em segundo plano na porta interna."""
    global bot_proc, BOT_PORT

    bin_path = "./fsb_bin"
    if not os.path.exists(bin_path):
        bin_path = "./fsb_app"
    if not os.path.exists(bin_path):
        bin_path = "./fsb"

    if os.path.exists(bin_path):
        os.chmod(bin_path, 0o755)

        env = os.environ.copy()
        env_file = "fsb.env"
        if os.path.exists(env_file):
            with open(env_file, "r") as f:
                for line in f:
                    line = line.strip()
                    if line and not line.startswith("#") and "=" in line:
                        k, v = line.split("=", 1)
                        env[k.strip()] = v.strip().strip('"').strip("'")

        raw_port = env.get("PORT", "").strip()
        BOT_PORT = "8038" if (not raw_port or raw_port == "7860") else raw_port
        env["PORT"] = BOT_PORT

        bot_proc = subprocess.Popen(
            [bin_path],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            env=env,
        )
        print(f"[HF-Launcher] Bot iniciado em segundo plano (porta interna {BOT_PORT}, logs silenciados).")
    else:
        print("[HF-Launcher] Erro: Binário do bot não encontrado!")


start_bot()

app = Server()


@app.api(name="status")
@spaces.GPU
def check_status():
    alive = bot_proc is not None and bot_proc.poll() is None
    return "Operacional - Zero Logs Registrados" if alive else "Bot inativo"


@app.api_route("/", methods=["GET", "HEAD"])
async def root(request: Request):
    alive = bot_proc is not None and bot_proc.poll() is None
    if request.method == "HEAD":
        return Response(status_code=200 if alive else 503)
    state = "Ativo" if alive else f"Parado (exit={bot_proc.poll() if bot_proc else 'N/A'})"
    return HTMLResponse(
        f"<h1>Status do Serviço</h1><p>Estado do bot: <b>{state}</b></p>",
        status_code=200,
    )


@app.api_route("/stream/{message_id}", methods=["GET", "HEAD"])
async def proxy_stream(message_id: str, request: Request):
    query = f"?{request.url.query}" if request.url.query else ""
    target_url = f"http://127.0.0.1:{BOT_PORT}/stream/{message_id}{query}"

    fwd_headers = {}
    for h in ("range", "if-range", "user-agent", "accept"):
        if h in request.headers:
            fwd_headers[h] = request.headers[h]

    timeout = httpx.Timeout(connect=10.0, read=None, write=30.0, pool=10.0)
    client = httpx.AsyncClient(timeout=timeout)
    try:
        req = client.build_request(request.method, target_url, headers=fwd_headers)
        upstream = await client.send(req, stream=True)
    except Exception:
        await client.aclose()
        return Response(status_code=502, content="Stream backend unavailable")

    passthrough = (
        "content-type",
        "content-length",
        "content-range",
        "accept-ranges",
        "content-disposition",
        "cache-control",
        "etag",
        "last-modified",
    )
    resp_headers = {
        k: upstream.headers[k]
        for k in passthrough
        if k in upstream.headers
    }

    if request.method == "HEAD":
        status = upstream.status_code
        await upstream.aclose()
        await client.aclose()
        return Response(status_code=status, headers=resp_headers)

    async def iter_stream():
        try:
            async for chunk in upstream.aiter_bytes(chunk_size=65536):
                yield chunk
        finally:
            await upstream.aclose()
            await client.aclose()

    return StreamingResponse(
        iter_stream(),
        status_code=upstream.status_code,
        headers=resp_headers,
    )


if __name__ == "__main__":
    app.launch(server_name="0.0.0.0", server_port=7860, ssr_mode=False)
