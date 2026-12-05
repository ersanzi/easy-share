"""FastAPI 入口。运行：uvicorn app.main:app --reload（在 knowledge/ 目录下）。"""
from __future__ import annotations

from app.jobs.store import JobConflict

import logging
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager

from fastapi import FastAPI
from fastapi.responses import JSONResponse
from starlette.concurrency import run_in_threadpool

from app.api.routes import router
from app.admin.routes import router as admin_router
from app.auth.routes import router as auth_router
from app.debug.routes import router as debug_router
from app.lab.routes import router as lab_router
from app.meetings.routes import router as meetings_router
from app.services import AppServices, build_services
from app.wps_addon.routes import router as wps_router

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s: %(message)s")

# AUTH_ENABLED=true 时要求登录的业务前缀；/auth、/health、/docs、/lab、/debug（回环守卫）不受令牌保护
_PROTECTED_PREFIXES = ("/documents", "/jobs", "/query", "/ingest", "/lab/api/uploads", "/meetings", "/stats")

# 控制面功能权限矩阵对这些前缀生效：知识问答（knowledge）、会议听记（meeting）。
# 企业部署仅接受控制面身份；未配置控制面的独立部署保留本地账号。
_FEATURE_PREFIXES = (
    ("/documents", "knowledge"),
    ("/jobs", "knowledge"),
    ("/stats", "knowledge"),
    ("/query", "knowledge"),
    ("/ingest", "knowledge"),
    ("/lab/api/uploads", "knowledge"),
    ("/meetings", "meeting"),
)


def _required_feature(path: str) -> str | None:
    for prefix, feature in _FEATURE_PREFIXES:
        if path.startswith(prefix):
            return feature
    return None


def create_app(services: AppServices | None = None) -> FastAPI:
    resolved_services = services or build_services()

    @asynccontextmanager
    async def lifespan(application: FastAPI) -> AsyncIterator[None]:
        application.state.services = resolved_services
        resolved_services.start()
        try:
            yield
        finally:
            resolved_services.close()

    application = FastAPI(
        title=resolved_services.config.app_name,
        description="EasyShare 知识平台计算面（解析、清洗、切块、索引与 RAG）",
        lifespan=lifespan,
    )
    application.state.services = resolved_services
    @application.exception_handler(JobConflict)
    async def job_conflict_handler(request, exc):
        return JSONResponse({"detail": str(exc)}, status_code=409)
    application.include_router(router)
    application.include_router(auth_router)
    application.include_router(lab_router)
    application.include_router(meetings_router)
    application.include_router(admin_router)
    application.include_router(debug_router)
    application.include_router(wps_router)

    @application.middleware("http")
    async def auth_middleware(request, call_next):
        enterprise = resolved_services.sso is not None or bool(resolved_services.config.control_plane_url)
        # 注销直接交给令牌所属权威处理；不要求先成功读取身份/权限，否则撤权后无法退出。
        if request.method == "POST" and request.url.path.rstrip("/") == "/auth/logout":
            return await call_next(request)
        # 企业模式不允许本地签发独立身份；已有本地令牌也不能绕过撤权。
        if enterprise and request.method == "POST" and request.url.path.rstrip("/") in ("/auth/bootstrap", "/auth/users"):
            return JSONResponse({"detail": "请通过企业账号服务登录和管理账号"}, status_code=403)
        # 独立部署由 auth_enabled 控制；企业部署始终强制身份与功能授权。
        # 令牌两处可取：Authorization 头，或 GET 请求的 ?token=（供 clean.md 引用链接直开）
        auth_header = request.headers.get("authorization", "")
        token = auth_header[7:].strip() if auth_header.lower().startswith("bearer ") else ""
        if not token and request.method == "GET":
            token = request.query_params.get("token", "")
        if token and resolved_services.users is not None:
            user = None
            if not enterprise:
                user = await run_in_threadpool(resolved_services.users.resolve_token, token)
            elif resolved_services.sso is not None:
                # 企业身份逐请求回查，远端不可用时没有本地后门。
                user = await run_in_threadpool(resolved_services.sso.resolve, token)
            if user:
                request.state.user = user
                if user.get("authority") == "ruoyi":
                    request.state.control_plane_token = token
        if (
            (resolved_services.config.auth_enabled or enterprise)
            and request.url.path.startswith(_PROTECTED_PREFIXES)
            and not hasattr(request.state, "user")
        ):
            return JSONResponse({"detail": "未登录或令牌无效"}, status_code=401)
        user = getattr(request.state, "user", None)
        feature = _required_feature(request.url.path)
        required = [feature] if feature else []
        # 会议归档是知识写入，不能靠会议权限绕过知识功能关闭。
        if request.url.path.startswith("/meetings/") and request.url.path.rstrip("/").endswith("/archive"):
            required.append("knowledge")
        if required and user is not None and user.get("authority") == "ruoyi":
            if any((user.get("features") or {}).get(name) is not True for name in required):
                return JSONResponse(
                    {"detail": "该功能已被管理员关闭，请联系管理员"}, status_code=403
                )
        if request.url.path == "/stats" and (user is None or user.get("role") != "admin"):
            return JSONResponse({"detail": "需要管理员权限"}, status_code=403)
        return await call_next(request)

    @application.get("/")
    def root() -> dict:
        return {
            "service": resolved_services.config.app_name,
            "docs": "/docs",
            "health": "/health",
            "local_lab": "/lab" if resolved_services.config.local_lab_enabled else None,
            "cockpit": "/lab/cockpit" if resolved_services.config.local_lab_enabled else None,
            "wps_addon": "/wps/ribbon.xml",
        }

    return application


app = create_app()
