from urllib.parse import parse_qsl, urlencode
from .audit import audit_log
from .auth import get_current_user


EXCLUDED_PATHS = {
    "/login",
    "/logout",
    "/favicon.ico",
}

EXCLUDED_PREFIXES = (
    "/api/",
    "/static/",
)


def should_audit_page_view(request, response):
    path = request.url.path

    if request.method != "GET":
        return False

    if response.status_code >= 400:
        return False

    if path in EXCLUDED_PATHS:
        return False

    return not path.startswith(EXCLUDED_PREFIXES)


async def audit_page_view_middleware(request, call_next):
    response = await call_next(request)

    if should_audit_page_view(request, response):
        user = get_current_user(request)

        if user:
            # Keep the audit event, but never persist OAuth credentials.
            target = request.url.path
            if target.startswith('/auth/eve/device/start/'):
                target = '/auth/eve/device/start/[redacted]'
            details = target
            if request.url.query:
                query = request.url.query
                if target.startswith('/auth/eve/'):
                    query = urlencode([(key, '[redacted]' if key in {'code', 'state'} else value)
                                       for key, value in parse_qsl(query, keep_blank_values=True)])
                details = f"{details}?{query}"

            audit_log(
                request,
                "page_view",
                user_id=user["id"],
                username=user["username"],
                target_type="page",
                target_id=target,
                details=details,
            )

    return response
