// 无全量分析时只建立指定入口的函数，供同一持久工程做定向取证。
import ghidra.app.script.GhidraScript;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.Function;

public class PrepareFocusedFunctions extends GhidraScript {
    @Override
    public void run() throws Exception {
        println("FOCUSED_SOURCE_SHA256=" + currentProgram.getExecutableSHA256());
        for (String value : getScriptArgs()) {
            Address address = toAddr(Long.parseUnsignedLong(value.replaceFirst("^0[xX]", ""), 16));
            Function function = getFunctionAt(address);
            if (function == null) {
                disassemble(address);
                function = createFunction(address, null);
            }
            println("FOCUSED_ENTRY=" + address + ";FUNCTION=" + (function == null ? "missing" : function.getName()));
        }
    }
}
