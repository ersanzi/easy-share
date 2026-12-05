package org.dromara.easyshare.drive;

import cn.dev33.satoken.SaManager;
import cn.dev33.satoken.config.SaTokenConfig;
import cn.dev33.satoken.context.SaTokenContext;
import cn.dev33.satoken.dao.SaTokenDao;
import cn.dev33.satoken.dao.SaTokenDaoDefaultImpl;
import cn.dev33.satoken.jwt.StpLogicJwtForSimple;
import cn.dev33.satoken.spring.SaTokenContextForSpringInJakartaServlet;
import cn.dev33.satoken.stp.StpLogic;
import cn.dev33.satoken.stp.StpUtil;
import cn.dev33.satoken.stp.parameter.SaLoginParameter;
import cn.hutool.http.useragent.UserAgentUtil;
import jakarta.servlet.ServletException;
import jakarta.servlet.http.HttpServletRequest;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.system.api.model.LoginUser;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.NullAndEmptySource;
import org.junit.jupiter.params.provider.ValueSource;
import org.springframework.mock.web.MockHttpServletRequest;
import org.springframework.mock.web.MockHttpServletResponse;
import org.springframework.test.web.servlet.MockMvc;
import org.springframework.test.web.servlet.setup.MockMvcBuilders;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.context.request.RequestContextHolder;

import java.util.Collections;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.*;
import static org.springframework.test.web.servlet.request.MockMvcRequestBuilders.post;
import static org.springframework.test.web.servlet.result.MockMvcResultMatchers.jsonPath;
import static org.springframework.test.web.servlet.result.MockMvcResultMatchers.status;

/** 真实 Servlet/MVC 请求和 LoginHelper 登录上下文，不用静态 mock 掩盖空头解析故障。 */
class LoginUserAgentFilterTest {
    private MockMvc mvc;
    private SaTokenConfig oldConfig;
    private SaTokenContext oldContext;
    private SaTokenDao oldDao;
    private StpLogic oldLogic;
    private SaTokenDaoDefaultImpl testDao;

    @BeforeEach
    void setup() {
        oldConfig = SaManager.getConfig();
        oldContext = SaManager.getSaTokenContext();
        oldDao = SaManager.getSaTokenDao();
        oldLogic = StpUtil.getStpLogic();
        SaManager.setConfig(new SaTokenConfig().setTokenName("Authorization").setTokenPrefix("Bearer")
            .setIsReadCookie(false).setJwtSecretKey("isolated-user-agent-test-secret-key").setIsPrint(false));
        SaManager.setSaTokenContext(new SaTokenContextForSpringInJakartaServlet());
        testDao = new SaTokenDaoDefaultImpl();
        SaManager.setSaTokenDao(testDao);
        StpUtil.setStpLogic(new StpLogicJwtForSimple());
        mvc = MockMvcBuilders.standaloneSetup(new LoginBoundary())
            .addFilters(new LoginUserAgentFilter()).build();
    }

    @AfterEach
    void teardown() {
        RequestContextHolder.resetRequestAttributes();
        StpUtil.setStpLogic(oldLogic);
        SaManager.setConfig(oldConfig);
        SaManager.setSaTokenContext(oldContext);
        SaManager.setSaTokenDao(oldDao);
        testDao.destroy();
    }

    @Test
    void unfilteredMissingHeaderReproducesRealLoginHelperFailure() {
        MockMvc unfiltered = MockMvcBuilders.standaloneSetup(new LoginBoundary()).build();
        ServletException failure = assertThrows(ServletException.class,
            () -> unfiltered.perform(post("/auth/login")));
        assertInstanceOf(NullPointerException.class, failure.getCause());
    }

    @ParameterizedTest
    @NullAndEmptySource
    @ValueSource(strings = {" ", "\t", "  \t  "})
    void missingOrBlankHeaderLogsInAsUnknownThroughRealLoginHelper(String header) throws Exception {
        var request = post("/auth/login").header("X-Forwarded-For", "198.51.100.17");
        if (header != null) {
            request.header("uSeR-aGeNt", header);
        }
        mvc.perform(request).andExpect(status().isOk())
            .andExpect(jsonPath("$.userAgent").value(LoginUserAgentFilter.UNKNOWN_USER_AGENT))
            .andExpect(jsonPath("$.browser").value("Unknown"))
            .andExpect(jsonPath("$.os").value("Unknown"))
            .andExpect(jsonPath("$.ip").value("198.51.100.17"))
            .andExpect(jsonPath("$.userId").value(42))
            .andExpect(jsonPath("$.token").isNotEmpty());
    }

    @ParameterizedTest
    @ValueSource(strings = {"Go-http-client/1.1", "Python-urllib/3.11",
        " Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36 "})
    void nonBlankHeaderIsPreservedExactly(String header) throws Exception {
        var parsed = UserAgentUtil.parse(header);
        assertNotNull(parsed);
        mvc.perform(post("/auth/login").header("User-Agent", header))
            .andExpect(status().isOk()).andExpect(jsonPath("$.userAgent").value(header))
            .andExpect(jsonPath("$.browser").value(parsed.getBrowser().getName()))
            .andExpect(jsonPath("$.os").value(parsed.getOs().getName()));
    }

    @ParameterizedTest
    @ValueSource(booleans = {false, true})
    void contextPathLoginAndAllHeaderAccessorsAgreeWithoutChangingOtherHeaders(boolean blankHeader) throws Exception {
        MockHttpServletRequest original = new MockHttpServletRequest("POST", "/control/auth/login");
        original.setContextPath("/control");
        original.setRemoteAddr("198.51.100.19");
        original.addHeader("Authorization", "Bearer unchanged");
        original.addHeader("X-Test", List.of("first", "second"));
        if (blankHeader) {
            original.addHeader("uSeR-aGeNt", List.of(" ", "\t"));
        }
        new LoginUserAgentFilter().doFilter(original, new MockHttpServletResponse(), (request, response) -> {
            HttpServletRequest wrapped = (HttpServletRequest) request;
            assertEquals("Unknown", wrapped.getHeader("USER-AGENT"));
            assertEquals(List.of("Unknown"), Collections.list(wrapped.getHeaders("user-agent")));
            assertEquals(1, Collections.list(wrapped.getHeaderNames()).stream()
                .filter("User-Agent"::equalsIgnoreCase).count());
            assertEquals("Bearer unchanged", wrapped.getHeader("Authorization"));
            assertEquals(List.of("first", "second"), Collections.list(wrapped.getHeaders("X-Test")));
            assertEquals("198.51.100.19", wrapped.getRemoteAddr());
        });
    }

    @ParameterizedTest
    @ValueSource(strings = {"/auth/logout", "/easyshare/knowledge/acl/presign-source", "/auth/login/extra"})
    void otherApisKeepOriginalRequestAndMissingHeader(String path) throws Exception {
        MockHttpServletRequest original = new MockHttpServletRequest("POST", path);
        new LoginUserAgentFilter().doFilter(original, new MockHttpServletResponse(), (request, response) -> {
            assertSame(original, request);
            assertNull(((HttpServletRequest) request).getHeader("User-Agent"));
        });
    }

    @Test
    void multipleNonBlankUserAgentHeadersKeepOriginalRequestAndValues() throws Exception {
        MockHttpServletRequest original = new MockHttpServletRequest("POST", "/auth/login");
        original.addHeader("User-Agent", List.of("Go-http-client/1.1", "Python-urllib/3.11"));
        new LoginUserAgentFilter().doFilter(original, new MockHttpServletResponse(), (request, response) -> {
            assertSame(original, request);
            assertEquals(List.of("Go-http-client/1.1", "Python-urllib/3.11"),
                Collections.list(((HttpServletRequest) request).getHeaders("User-Agent")));
        });
    }

    @Test
    void blankFirstHeaderWithValidLaterHeaderLogsInAsUnknownThroughRealLoginHelper() throws Exception {
        MockMvc unfiltered = MockMvcBuilders.standaloneSetup(new LoginBoundary()).build();
        ServletException failure = assertThrows(ServletException.class,
            () -> unfiltered.perform(post("/auth/login").header("User-Agent", "", "Go-http-client/1.1")));
        assertInstanceOf(NullPointerException.class, failure.getCause());

        mvc.perform(post("/auth/login").header("User-Agent", "", "Go-http-client/1.1"))
            .andExpect(status().isOk())
            .andExpect(jsonPath("$.userAgent").value("Unknown"))
            .andExpect(jsonPath("$.browser").value("Unknown"))
            .andExpect(jsonPath("$.os").value("Unknown"))
            .andExpect(jsonPath("$.userId").value(42))
            .andExpect(jsonPath("$.token").isNotEmpty());
    }

    @Test
    void validFirstHeaderWithBlankLaterHeaderPreservesRequestAndRealLoginContext() throws Exception {
        String header = "Go-http-client/1.1";
        MockHttpServletRequest original = new MockHttpServletRequest("POST", "/auth/login");
        original.addHeader("User-Agent", List.of(header, ""));
        new LoginUserAgentFilter().doFilter(original, new MockHttpServletResponse(), (request, response) -> {
            assertSame(original, request);
            assertEquals(List.of(header, ""),
                Collections.list(((HttpServletRequest) request).getHeaders("User-Agent")));
        });
        var parsed = UserAgentUtil.parse(header);
        mvc.perform(post("/auth/login").header("User-Agent", header, ""))
            .andExpect(status().isOk())
            .andExpect(jsonPath("$.userAgent").value(header))
            .andExpect(jsonPath("$.browser").value(parsed.getBrowser().getName()))
            .andExpect(jsonPath("$.os").value(parsed.getOs().getName()))
            .andExpect(jsonPath("$.userId").value(42))
            .andExpect(jsonPath("$.token").isNotEmpty());
    }

    @RestController
    static class LoginBoundary {
        @PostMapping("/auth/login")
        Map<String, Object> login(HttpServletRequest request) {
            LoginUser user = new LoginUser();
            user.setUserId(42L);
            user.setUserType("sys_user");
            user.setUsername("user-agent-boundary");
            user.setLoginLocation("fixture-location"); // 跳过外部 IP 地理查询，仍由真实请求填入 IP。
            LoginHelper.login(user, new SaLoginParameter());
            return Map.of("userAgent", request.getHeader("User-Agent"), "browser", user.getBrowser(),
                "os", user.getOs(), "ip", user.getIpaddr(), "userId", LoginHelper.getUserId(),
                "token", StpUtil.getTokenValue());
        }
    }
}
