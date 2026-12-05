package org.dromara.easyshare.drive;

import jakarta.servlet.FilterChain;
import jakarta.servlet.ServletException;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletRequestWrapper;
import jakarta.servlet.http.HttpServletResponse;
import org.springframework.core.Ordered;
import org.springframework.core.annotation.Order;
import org.springframework.stereotype.Component;
import org.springframework.web.filter.OncePerRequestFilter;

import java.io.IOException;
import java.util.Collections;
import java.util.Enumeration;
import java.util.List;

/**
 * 标准 HTTP 客户端可以不发送 User-Agent；登录审计将这类终端记为 Unknown。
 * 在请求上下文捕获前补齐可选头，避免上游 LoginHelper 解析空值后解引用 null。
 */
@Component
@Order(Ordered.HIGHEST_PRECEDENCE + 10)
public class LoginUserAgentFilter extends OncePerRequestFilter {
    private static final String USER_AGENT = "User-Agent";
    static final String UNKNOWN_USER_AGENT = "Unknown";

    @Override
    protected void doFilterInternal(HttpServletRequest request, HttpServletResponse response,
                                    FilterChain chain) throws ServletException, IOException {
        String userAgent = request.getHeader(USER_AGENT);
        if (!(request.getContextPath() + "/auth/login").equals(request.getRequestURI())
            || (userAgent != null && !userAgent.isBlank())) {
            chain.doFilter(request, response);
            return;
        }
        chain.doFilter(new HttpServletRequestWrapper(request) {
            @Override
            public String getHeader(String name) {
                return USER_AGENT.equalsIgnoreCase(name) ? UNKNOWN_USER_AGENT : super.getHeader(name);
            }

            @Override
            public Enumeration<String> getHeaders(String name) {
                return USER_AGENT.equalsIgnoreCase(name)
                    ? Collections.enumeration(List.of(UNKNOWN_USER_AGENT)) : super.getHeaders(name);
            }

            @Override
            public Enumeration<String> getHeaderNames() {
                List<String> names = Collections.list(super.getHeaderNames());
                if (names.stream().noneMatch(USER_AGENT::equalsIgnoreCase)) {
                    names.add(USER_AGENT);
                }
                return Collections.enumeration(names);
            }
        }, response);
    }
}
