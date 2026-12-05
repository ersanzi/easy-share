package org.dromara.easyshare.drive;

import cn.dev33.satoken.SaManager;
import cn.dev33.satoken.config.SaTokenConfig;
import cn.dev33.satoken.context.SaTokenContext;
import cn.dev33.satoken.dao.SaTokenDao;
import cn.dev33.satoken.dao.SaTokenDaoDefaultImpl;
import cn.dev33.satoken.exception.NotLoginException;
import cn.dev33.satoken.interceptor.SaInterceptor;
import cn.dev33.satoken.jwt.StpLogicJwtForSimple;
import cn.dev33.satoken.spring.SaTokenContextForSpringInJakartaServlet;
import cn.dev33.satoken.stp.StpLogic;
import cn.dev33.satoken.stp.StpUtil;
import cn.dev33.satoken.stp.parameter.SaLoginParameter;
import org.dromara.common.core.exception.ServiceException;
import org.dromara.common.satoken.utils.LoginHelper;
import org.dromara.easyshare.drive.domain.SysConfigRow;
import org.dromara.easyshare.drive.mapper.SysConfigRowMapper;
import org.dromara.easyshare.drive.service.KnowledgeAclService;
import org.junit.jupiter.api.*;
import org.springframework.http.ResponseEntity;
import org.springframework.mock.web.MockHttpServletRequest;
import org.springframework.mock.web.MockHttpServletResponse;
import org.springframework.test.web.servlet.MockMvc;
import org.springframework.test.web.servlet.setup.MockMvcBuilders;
import org.springframework.web.bind.annotation.ExceptionHandler;
import org.springframework.web.bind.annotation.RestControllerAdvice;
import org.springframework.web.context.request.RequestContextHolder;
import org.springframework.web.context.request.ServletRequestAttributes;

import static org.mockito.Mockito.*;
import static org.springframework.test.web.servlet.request.MockMvcRequestBuilders.post;
import static org.springframework.test.web.servlet.result.MockMvcResultMatchers.status;

/** 真实 JWT、登录注解与 MVC 入口；不以伪造 LoginHelper 绕过用户认证。 */
class KnowledgeSourceAuthenticationTest {
    private KnowledgeAclService service;
    private SysConfigRowMapper configs;
    private MockMvc mvc;
    private String token;
    private SaTokenConfig oldConfig;
    private SaTokenContext oldContext;
    private SaTokenDao oldDao;
    private StpLogic oldLogic;
    private SaTokenDaoDefaultImpl testDao;

    @BeforeEach void setup() {
        oldConfig = SaManager.getConfig(); oldContext = SaManager.getSaTokenContext();
        oldDao = SaManager.getSaTokenDao(); oldLogic = StpUtil.getStpLogic();
        SaManager.setConfig(new SaTokenConfig().setTokenName("Authorization").setTokenPrefix("Bearer")
            .setIsReadCookie(false).setJwtSecretKey("isolated-test-jwt-secret-key").setIsPrint(false));
        SaManager.setSaTokenContext(new SaTokenContextForSpringInJakartaServlet());
        testDao = new SaTokenDaoDefaultImpl(); SaManager.setSaTokenDao(testDao);
        StpUtil.setStpLogic(new StpLogicJwtForSimple());
        RequestContextHolder.setRequestAttributes(new ServletRequestAttributes(new MockHttpServletRequest(), new MockHttpServletResponse()));
        token = StpUtil.getStpLogic().createLoginSession("2", new SaLoginParameter().setExtra(LoginHelper.USER_KEY, 2L));
        RequestContextHolder.resetRequestAttributes();
        service = mock(KnowledgeAclService.class); configs = mock(SysConfigRowMapper.class);
        SysConfigRow config = new SysConfigRow(); config.setConfigValue("fixture-service-secret");
        when(configs.selectOne(any())).thenReturn(config);
        when(service.presignSource(any(), eq(2L))).thenReturn(new KnowledgeAclService.SourceVo(
            "http://rustfs:9000/signed", "42", "3", "a".repeat(64), 6));
        mvc = MockMvcBuilders.standaloneSetup(new KnowledgeAclController(service, configs))
            .addInterceptors(new SaInterceptor()).setControllerAdvice(new FailureAdvice()).build();
    }

    @AfterEach void teardown() {
        RequestContextHolder.resetRequestAttributes();
        StpUtil.setStpLogic(oldLogic); SaManager.setConfig(oldConfig);
        SaManager.setSaTokenContext(oldContext); SaManager.setSaTokenDao(oldDao);
        testDao.destroy();
    }

    @Test void authenticatedUserAndServiceSecretReachServiceWithJwtPrincipal() throws Exception {
        mvc.perform(post("/easyshare/knowledge/acl/presign-source").contentType("application/json")
            .header("Authorization", "Bearer " + token).header("X-Service-Secret", "fixture-service-secret")
            .content("{\"fileId\":\"42\",\"expectedVersionId\":\"3\",\"userId\":999,\"internal\":false}"))
            .andExpect(status().isOk());
        verify(service).presignSource(new KnowledgeAclController.SourceBo("42", "3"), 2L);
    }

    @Test void serviceSecretAloneAndInvalidJwtCannotBypassClassLoginAnnotation() throws Exception {
        mvc.perform(post("/easyshare/knowledge/acl/presign-source").contentType("application/json")
            .header("X-Service-Secret", "fixture-service-secret")
            .content("{\"fileId\":\"42\",\"expectedVersionId\":\"3\"}")).andExpect(status().isUnauthorized());
        mvc.perform(post("/easyshare/knowledge/acl/presign-source").contentType("application/json")
            .header("Authorization", "Bearer invalid-jwt").header("X-Service-Secret", "fixture-service-secret")
            .content("{\"fileId\":\"42\",\"expectedVersionId\":\"3\"}")).andExpect(status().isUnauthorized());
        verifyNoInteractions(service, configs);
    }

    @Test void userJwtAloneWrongSecretAndUnconfiguredSecretAllFailClosed() throws Exception {
        mvc.perform(post("/easyshare/knowledge/acl/presign-source").contentType("application/json")
            .header("Authorization", "Bearer " + token)
            .content("{\"fileId\":\"42\",\"expectedVersionId\":\"3\"}")).andExpect(status().isForbidden());
        for (String secret : new String[]{"", "wrong-secret", "fixture-service-secret "}) {
            mvc.perform(post("/easyshare/knowledge/acl/presign-source").contentType("application/json")
                .header("Authorization", "Bearer " + token).header("X-Service-Secret", secret)
                .content("{\"fileId\":\"42\",\"expectedVersionId\":\"3\"}")).andExpect(status().isForbidden());
        }
        when(configs.selectOne(any())).thenReturn(null);
        mvc.perform(post("/easyshare/knowledge/acl/presign-source").contentType("application/json")
            .header("Authorization", "Bearer " + token).header("X-Service-Secret", "fixture-service-secret")
            .content("{\"fileId\":\"42\",\"expectedVersionId\":\"3\"}")).andExpect(status().isForbidden());
        var blank = new SysConfigRow(); blank.setConfigValue("  ");
        when(configs.selectOne(any())).thenReturn(blank);
        mvc.perform(post("/easyshare/knowledge/acl/presign-source").contentType("application/json")
            .header("Authorization", "Bearer " + token).header("X-Service-Secret", "fixture-service-secret")
            .content("{\"fileId\":\"42\",\"expectedVersionId\":\"3\"}")).andExpect(status().isForbidden());
        verifyNoInteractions(service);
    }

    @RestControllerAdvice
    static class FailureAdvice {
        @ExceptionHandler(NotLoginException.class)
        ResponseEntity<String> notLoggedIn() { return ResponseEntity.status(401).body("login required"); }
        @ExceptionHandler(ServiceException.class)
        ResponseEntity<String> unauthorizedService() { return ResponseEntity.status(403).body("service denied"); }
    }
}
