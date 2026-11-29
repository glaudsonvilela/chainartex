// SPDX-License-Identifier: MIT
pragma solidity 0.8.20;
import "../src/Vault.sol";
contract Caller {
    function attempt(address target) external returns (bool) {
        (bool ok,) = target.call(abi.encodeWithSignature("setAmount(uint256)", 7));
        return ok;
    }
}
contract PropertiesTest {
    function testUnsafeAuthorization() public {
        UnsafeVault target = new UnsafeVault();
        Caller caller = new Caller();
        require(!caller.attempt(address(target)), "unauthorized write accepted");
    }
    function testSafeAuthorization() public {
        SafeVault target = new SafeVault();
        Caller caller = new Caller();
        require(!caller.attempt(address(target)), "unauthorized write accepted");
        require(target.amount() == 0, "state changed");
    }
    function testUnsafeAccounting() public {
        UnsafeLedger target = new UnsafeLedger();
        target.deposit(3);
        target.deposit(5);
        require(target.balance() == 8, "deposit overwrites balance");
    }
    function testSafeAccounting() public {
        SafeLedger target = new SafeLedger();
        target.deposit(3);
        target.deposit(5);
        require(target.balance() == 8, "deposit overwrites balance");
    }
}
