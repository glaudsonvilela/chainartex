// SPDX-License-Identifier: MIT
pragma solidity 0.8.20;
contract Base {
    address public owner;
    constructor() { owner = msg.sender; }
}
contract UnsafeVault is Base {
    uint256 public amount;
    function setAmount(uint256 value) external { amount = value; }
}
contract SafeVault is Base {
    uint256 public amount;
    function setAmount(uint256 value) external {
        require(msg.sender == owner, "owner");
        amount = value;
    }
    function deposit(uint256 value) external { amount += value; }
    function deposit(uint256 value, address) external { amount += value; }
}
contract UnsafeLedger {
    uint256 public balance;
    function deposit(uint256 value) external { balance = value; }
}
contract SafeLedger {
    uint256 public balance;
    function deposit(uint256 value) external { balance += value; }
}
